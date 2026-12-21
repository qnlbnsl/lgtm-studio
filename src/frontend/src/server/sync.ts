// Keeps the store in step with the server.
//
// A collection that has moved to the contract is read here and nowhere else. The server sends
// it once and then sends each change. Compatibility workspaces also hold sample collections.
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { AgentService } from '@lgtm/api/agents';
import { ClientState, FailedClientRequestKind, type Client, type WatchClientsResponse } from '@lgtm/api/clients';
import { MapState } from '@lgtm/api/map';
import { PreviewState, type ImportPreviewFailure, type Preview } from '@lgtm/api/preview';
import { ProjectService, WatchProjectsResponseSchema, type Project as ProjectRecord, type WatchProjectsResponse } from '@lgtm/api/projects';
import { SignInResult } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { FRAMED, parseRoute, persist, store, swap, update } from '../lib';
import type { FailedMachineRequest, JoiningClient, Machine, Repo, State } from '../types';
import { BadAddress, SAMPLE, addressLabel, fixedAddress, rememberAddress, rememberedAddress, serverUrl } from './address';
import { CONTRACT, WrongServer, api, onServer, openServer, selectServer, type Api, type ServerCandidate } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { agentRecordsReady, applyAgentMachineChange, projectAgentRecords, reopenAgentWatch, startAgentRecords, type WatchDelivery } from './agent-records';
import { applyRepositoryChange } from './repositories';
import { requestsOffered, startRequestRecords } from './requests';
import { stopWorkRecords } from './work-records';
import { rolesOf, testsOffered } from './tests';
import { serviceSettings } from './settings';
import { t } from '../texts';
import { passWelcome } from '../welcome';

const toMachine = (c: Client, repositoryMode: boolean): Machine => ({
  id: c.id, name: c.name, role: c.hostsServer ? 'master' : 'worker',
  status: c.state === ClientState.ONLINE ? 'online' : c.state === ClientState.OFFLINE ? 'offline' : 'pairing',
  failedRequests: c.failedRequests?.flatMap<FailedMachineRequest>(({ id, kind, failedAt }) =>
    id && failedAt && (kind === FailedClientRequestKind.SCAN_HARNESSES || kind === FailedClientRequestKind.RESTART)
      ? [{ id, kind, failedAt: timestampMs(failedAt) }] : []) ?? [],
  here: c.hostsServer, slots: { used: 0, limit: c.agentLimit },
  lastSeen: c.lastSeen ? timestampMs(c.lastSeen) : repositoryMode ? Number.NaN : 0,
  address: c.address, workspace: c.workspace, os: c.os, connectedFor: c.connectedAt ? Date.now() - timestampMs(c.connectedAt) : 0,
  cpu: repositoryMode ? c.cpuPercent : c.cpuPercent ?? 0, mem: repositoryMode ? c.memoryPercent : c.memoryPercent ?? 0,
  cores: c.cores, ram: c.memoryGigabytes, version: c.version,
  harnesses: c.harnessesScanned ? Object.fromEntries(c.harnesses.map((h) => [h.harness, h.version ?? null])) : null,
  // The roles and a runner's facts of stage 2, part 11. Screens read them through machineRoles in ./tests.
  roles: rolesOf(c),
});
const toJoining = (c: Client): JoiningClient => ({
  id: c.id, host: c.name, address: c.address, os: c.os, cores: c.cores, ram: c.memoryGigabytes, tokenId: c.tokenId,
  hostsServer: c.hostsServer,
});
const waits = (c: Client) => c.state === ClientState.WAITING_FOR_APPROVAL;

/** What a failed call says, as a sentence for the page. */
export function reason(e: unknown): string {
  if (e instanceof BadAddress || e instanceof WrongServer) return e.message;
  if (e instanceof ConnectError) return e.rawMessage || t('server.sync.reason.the_server_refused_the_request');
  return t('server.sync.reason.the_server_did_not_answer');
}

let selectWorkspace: ((repositoryMode: boolean) => void) | null = null;
let generation = 0;
let selected: ServerCandidate | null = null;
let authIntent = 0;
let retainDraftsFor: ServerCandidate | null = null;
const credentialTimeout = 6000;
const cookieWriters = new Map<string, Promise<void>>();
const cookieHost = (url: string) => url === SAMPLE ? SAMPLE : new URL(url).hostname;

function writeCookie<T>(url: string, write: () => Promise<T>): Promise<T> {
  const host = cookieHost(url);
  const reply = (cookieWriters.get(host) ?? Promise.resolve()).then(write);
  const tail = reply.then(() => {}, () => {});
  cookieWriters.set(host, tail);
  void tail.then(() => { if (cookieWriters.get(host) === tail) cookieWriters.delete(host); });
  return reply;
}

export interface SessionScope {
  clients: Api;
  url: string;
  signal: AbortSignal;
  isCurrent(): boolean;
}

let session: SessionScope | null = null;
let controller: AbortController | null = null;

interface WatchAttempt { openedAt: number; initialized: boolean; restart(): void }
export interface WatchFeed { attempt?: WatchAttempt; controller: AbortController }
const watchObservers = new WeakMap<SessionScope, Set<() => void>>();
let machineFeed: WatchFeed | null = null;
let repositoryFeed: WatchFeed | null = null;
let stopAgentRecords: (() => void) | undefined;
let stopRequestRecords: (() => void) | undefined;

interface ConnectionWatch {
  attempts: Set<WatchAttempt>;
  paused?: AbortController;
  retry?: Promise<void>;
  timer?: ReturnType<typeof setTimeout>;
  interval: number;
  activityAt: number;
}
const connectionWatches = new WeakMap<SessionScope, ConnectionWatch>();

/** The selected real server can rediscover its authenticated session. */
export function canReconnect(): boolean {
  return !!session && store.state.server.repositoryMode && !!selected?.server.services.includes(SettingsService.typeName);
}

/** Changes the deadline for the next quiet-watch check, in browser seconds. */
export function setWebsiteCheckInterval(scope: SessionScope, seconds: number, enabled: boolean): void {
  const connection = connectionWatches.get(scope);
  if (!connection || !scope.isCurrent()) return;
  connection.interval = enabled ? Math.min(120, Math.max(5, seconds)) * 1000 : 0;
  scheduleWebsiteCheck(scope, connection);
}

function scheduleWebsiteCheck(scope: SessionScope, connection: ConnectionWatch): void {
  clearTimeout(connection.timer);
  if (!scope.isCurrent() || connection.retry || !connection.interval) return;
  const delay = Math.max(0, connection.activityAt + connection.interval - Date.now());
  connection.timer = setTimeout(() => { void checkWebsiteConnection(scope, connection, false); }, delay);
}

function pauseWatches(scope: SessionScope, connection: ConnectionWatch): void {
  if (connection.paused) return;
  connection.paused = new AbortController();
  connection.attempts.forEach((attempt) => attempt.restart());
  update((s) => finishWatchUpdate(s, scope));
}

function checkWebsiteConnection(scope: SessionScope, connection: ConnectionWatch, immediate: boolean): Promise<void> {
  if (immediate || store.state.conn.status !== 'live') pauseWatches(scope, connection);
  if (connection.retry) return connection.retry;
  clearTimeout(connection.timer);
  connection.retry = (async () => {
    try {
      const result = await scope.clients.session.getServer({}, { signal: scope.signal, timeoutMs: credentialTimeout });
      if (!scope.isCurrent()) return;
      if (result.product !== 'lgtm-studio' || result.contract !== CONTRACT) {
        pauseWatches(scope, connection);
        return;
      }
      if (!result.signedIn) {
        expireSession(scope, new ConnectError(t('server.sync.reason.the_server_refused_the_request'), Code.Unauthenticated), true);
        return;
      }
      const paused = connection.paused;
      connection.paused = undefined;
      if (paused) {
        selected?.reopenWatches?.();
        paused.abort();
      }
      else if (store.state.conn.status === 'live') update((s) => { s.conn.lastHeard = Date.now(); });
    } catch (error) {
      if (scope.isCurrent() && !expireSession(scope, error, true)) pauseWatches(scope, connection);
    } finally {
      connection.retry = undefined;
      connection.activityAt = Date.now();
      scheduleWebsiteCheck(scope, connection);
    }
  })();
  return connection.retry;
}

/** Immediately rediscovers the selected server without replacing the browser's session or drafts. */
export function reconnectNow(): Promise<void> | undefined {
  const scope = session;
  const connection = scope && connectionWatches.get(scope);
  if (scope && connection && canReconnect()) return checkWebsiteConnection(scope, connection, true);
}

/** Captures the clients and lifetime that own a protected operation. */
export function captureSession(): SessionScope | null { return session; }

/** Opens a fresh Agent watch without restarting the other collections. */
export function refreshAgents(scope: SessionScope): void {
  if (scope !== session || !stopAgentRecords) return;
  reopenAgentWatch(scope);
  update((s) => finishWatchUpdate(s, scope));
}

/** Updates projections that combine watches before the store notifies their readers. */
export function observeWatchUpdates(scope: SessionScope, observe: () => void): () => void {
  let observers = watchObservers.get(scope);
  if (!observers) watchObservers.set(scope, observers = new Set());
  observers.add(observe);
  return () => { observers.delete(observe); };
}

/** Returns the repository list once the current attempt has received its initial snapshot. */
export function currentRepositorySnapshot(): { openedAt: number; repos: readonly Repo[] } | undefined {
  const attempt = repositoryFeed?.attempt;
  if (attempt?.initialized) return { openedAt: attempt.openedAt, repos: store.state.repos };
}

/** Opens a fresh repository watch without restarting the machine watch. */
export function refreshRepositories(): void {
  const scope = captureSession();
  if (!scope || !repositoryFeed) return;
  repositoryFeed.controller.abort();
  startRepositoryWatch(scope);
  update(updateWatchConnection);
}

function stopWatching(): void {
  session = null;
  machineFeed = null;
  repositoryFeed = null;
  stopAgentRecords?.();
  stopAgentRecords = undefined;
  stopRequestRecords?.();
  stopRequestRecords = undefined;
  stopWorkRecords();
  projectRecords = new Map();
  projectKeys.clear();
  controller?.abort();
  controller = null;
}

function startSession(server: ServerCandidate): void {
  const signal = (controller = new AbortController()).signal;
  const scope: SessionScope = { clients: server.clients, url: server.url, signal, isCurrent: () => session === scope };
  session = scope;
  if (server.url !== SAMPLE && !server.server.sample && server.server.services.includes(SettingsService.typeName)) {
    const connection: ConnectionWatch = { attempts: new Set(), interval: 15_000, activityAt: Date.now() };
    connectionWatches.set(scope, connection);
    signal.addEventListener('abort', () => clearTimeout(connection.timer), { once: true });
  }
}

function clearMachines(s: State): void {
  s.server.synced = false;
  s.machines = [];
  s.joining = [];
}

function clearRepositorySession(s: State, retainDrafts = false): void {
  clearMachines(s);
  s.repos = [];
  Object.assign(s, {
    expanded: {}, inspecting: {}, ui: {}, dialog: null, pending: {}, toasts: [],
    phoneOffer: null, machineDetails: null, subscriptions: [], projects: [], teams: [], agents: [], chatAgents: undefined, pendingProposals: undefined,
    epics: [], sprints: [], tasks: [], requests: [], threads: {}, channels: [], posts: [], notifications: [],
    define: {}, worktrees: [], gitUi: {}, mocks: {}, design: {}, workflow: {}, boardRead: {}, boardUnread: {},
    boardRevision: 0, boardDetails: {}, taskDetails: {}, setupData: null, boardAgents: {}, projectLeadSettings: {},
    usage: { rows: [], limits: {}, review: { ranAt: 0, findings: [] } },
  });
  if (!retainDrafts) s.drafts = Object.create(null);
  s.terminal.byProject = {};
  s.conn = { status: 'reconnecting', lastHeard: retainDrafts ? s.conn.lastHeard : 0 };
}

/** Ends the current session when a protected request reports that it has expired. */
export function expireSession(scope: SessionScope, error: unknown, retainDrafts = false): boolean {
  if (!scope.isCurrent() || !(error instanceof ConnectError) || error.code !== Code.Unauthenticated) return false;
  authIntent++;
  retainDraftsFor = retainDrafts ? selected : null;
  stopWatching();
  update((s) => {
    s.session.status = s.server.synced ? 'expired' : 'out';
    if (s.server.repositoryMode) clearRepositorySession(s, retainDrafts);
    else s.server.synced = false;
  });
  return true;
}

export function waitForRetry(signal: AbortSignal, delay?: number): Promise<void> {
  if (signal.aborted) return Promise.resolve();
  return new Promise((done) => {
    const timer = delay === undefined ? undefined : setTimeout(finish, delay);
    signal.addEventListener('abort', finish, { once: true });
    function finish() {
      clearTimeout(timer);
      signal.removeEventListener('abort', finish);
      done();
    }
  });
}

function applyClientChange(s: State, frame: WatchClientsResponse): void {
  const { change } = frame;
  if (change.case === 'all') {
    s.machines = change.value.clients.filter((c) => !waits(c)).map((c) => toMachine(c, s.server.repositoryMode));
    s.joining = change.value.clients.filter(waits).map(toJoining);
  } else if (change.case === 'saved') {
    const c = change.value;
    // A saved machine keeps its place in its list. Each machine reports every few seconds, and a
    // list that put the reporting machine last changed its order with every report.
    const machineAt = s.machines.findIndex((m) => m.id === c.id);
    const joiningAt = s.joining.findIndex((j) => j.id === c.id);
    if (waits(c)) {
      if (machineAt >= 0) s.machines.splice(machineAt, 1);
      if (joiningAt >= 0) s.joining[joiningAt] = toJoining(c);
      else s.joining.push(toJoining(c));
    } else {
      if (joiningAt >= 0) s.joining.splice(joiningAt, 1);
      if (machineAt >= 0) s.machines[machineAt] = toMachine(c, s.server.repositoryMode);
      else s.machines.push(toMachine(c, s.server.repositoryMode));
    }
  } else if (change.case === 'removedId') {
    s.machines = s.machines.filter((m) => m.id !== change.value);
    s.joining = s.joining.filter((j) => j.id !== change.value);
  }
  if (s.server.agentMode) applyAgentMachineChange(s, frame);
}

export function machineWatchReady(scope: SessionScope): boolean {
  return scope === session && !!machineFeed?.attempt?.initialized;
}

export function workspaceWatchReady(scope: SessionScope): boolean {
  return machineWatchReady(scope) && !!repositoryFeed?.attempt?.initialized;
}

function updateWatchConnection(s: State): void {
  const live = session && !connectionWatches.get(session)?.paused &&
    workspaceWatchReady(session) && (!s.server.agentMode || agentRecordsReady(session));
  if (live) {
    s.server.synced = true;
    delete s.conn.watchError;
  }
  if (live || s.conn.status !== 'offline') s.conn.status = live ? 'live' : 'reconnecting';
}

function finishWatchUpdate(s: State, scope: SessionScope): void {
  markArchivedProjects(s);
  if (s.server.repositoryMode && session === scope) updateWatchConnection(s);
  watchObservers.get(scope)?.forEach((observe) => observe());
}

export async function followWatch<T extends { change: { case: string | undefined } }>(
  scope: SessionScope,
  feed: WatchFeed,
  open: (signal: AbortSignal) => AsyncIterable<T>,
  apply: (s: State, frame: T) => void,
  deliver?: WatchDelivery,
  restartOn?: (frame: T) => boolean,
): Promise<void> {
  const signal = AbortSignal.any([scope.signal, feed.controller.signal]);
  const repositoryMode = store.state.server.repositoryMode;
  const connection = connectionWatches.get(scope);
  for (let wait = 500; !signal.aborted && scope.isCurrent();) {
    if (connection?.paused) {
      await waitForRetry(AbortSignal.any([signal, connection.paused.signal]));
      continue;
    }
    const restart = new AbortController();
    const attempt: WatchAttempt = {
      openedAt: performance.now(),
      initialized: false,
      restart() {
        attempt.initialized = false;
        restart.abort();
      },
    };
    const attemptSignal = AbortSignal.any([signal, restart.signal]);
    feed.attempt = attempt;
    connection?.attempts.add(attempt);
    const ownsAttempt = () => scope.isCurrent() && !signal.aborted && feed.attempt === attempt;
    const current = () => ownsAttempt() && !restart.signal.aborted;
    const accept = (frame: T): boolean => {
      if (!current()) return false;
      if (restartOn?.(frame)) {
        attempt.restart();
        update((s) => finishWatchUpdate(s, scope));
        return false;
      }
      const kind = frame.change.case;
      if (kind === 'all') attempt.initialized = true;
      if (repositoryMode && (!attempt.initialized || kind === undefined)) return false;
      wait = 500;
      if (connection) {
        connection.activityAt = Date.now();
        scheduleWebsiteCheck(scope, connection);
      }
      update((s) => {
        apply(s, frame);
        if (!repositoryMode && kind === 'all') {
          s.server.synced = true;
          s.conn.status = 'live';
        }
        s.conn.lastHeard = Date.now();
        finishWatchUpdate(s, scope);
      });
      return true;
    };
    try {
      for await (const frame of open(attemptSignal)) {
        if (!current()) break;
        if (deliver) deliver(accept, frame);
        else accept(frame);
      }
    } catch (e) {
      if (!ownsAttempt() || (current() && expireSession(scope, e))) return;
      if (!repositoryMode) update((s) => { s.conn.status = 'reconnecting'; });
      // Before the first records arrive, the page has nothing else to show, so it says why the watch errored.
      else if (current()) update((s) => { if (!s.server.synced) s.conn.watchError = reason(e); });
    } finally {
      if (!ownsAttempt()) connection?.attempts.delete(attempt);
    }
    if (!ownsAttempt()) return;
    feed.attempt = undefined;
    if ((repositoryMode && session === scope) || watchObservers.get(scope)?.size) {
      update((s) => finishWatchUpdate(s, scope));
    }
    await waitForRetry(attemptSignal, wait);
    connection?.attempts.delete(attempt);
    wait = restart.signal.aborted ? 500 : Math.min(wait * 2, 8000);
  }
}

function startRepositoryWatch(scope: SessionScope): void {
  const feed = { controller: new AbortController() };
  repositoryFeed = feed;
  void followWatch(scope, feed, (signal) => scope.clients.projects.watchRepositories({}, { signal }), (s, frame) => {
    applyRepositoryChange(s, frame);
    if (s.server.agentMode) projectAgentRecords(s);
  });
}

// Reads the collections the server owns and follows their changes until the session ends.
function watch(scope: SessionScope): void {
  const feed = { controller: new AbortController() };
  machineFeed = feed;
  void followWatch(scope, feed, (signal) => scope.clients.clients.watchClients({}, { signal }), applyClientChange);
  if (store.state.server.repositoryMode) startRepositoryWatch(scope);
  if (store.state.server.agentMode) stopAgentRecords = startAgentRecords(scope, followProjectRecords);
  // A server without the request service has no requests, and a watch of it would only retry.
  if (store.state.server.agentMode && requestsOffered()) stopRequestRecords = startRequestRecords(scope);
  const connection = connectionWatches.get(scope);
  if (connection && store.state.server.repositoryMode) {
    serviceSettings();
    scheduleWebsiteCheck(scope, connection);
  }
}

/** Starts reading the server's records, when nothing reads them yet. */
export function ensureReading(): void {
  const scope = captureSession();
  if (scope && !machineFeed && store.state.session.status === 'in') watch(scope);
}

function forgetSelection(): number {
  generation++;
  retainDraftsFor = null;
  stopWatching();
  selected = null;
  selectServer(null);
  return generation;
}

/** Connects to a server and, when the browser is signed in there, starts reading it. */
export async function connect(text: string, onReady?: () => void): Promise<void> {
  const select = selectWorkspace;
  if (!select) return;
  const mine = forgetSelection();
  if (store.state.server.repositoryMode) update(clearRepositorySession);
  let url: string;
  try { url = serverUrl(text); } catch (e) { update((s) => { s.server = { ...s.server, status: 'ask', agentMode: false, error: reason(e) }; }); return; }
  update((s) => { s.server = { status: 'connecting', address: text, label: addressLabel(url), sample: url === SAMPLE, repositoryMode: s.server.repositoryMode, synced: false, fixed: fixedAddress() !== null }; });
  try {
    // Discovery observes the cookie left by the writers queued before it.
    await cookieWriters.get(cookieHost(url));
    if (generation !== mine) return;
    // The sample inside the page has no cookie, so it remembers the session the way the mock always did.
    const candidate = await openServer(url, { signedIn: persist('session', 'in') === 'in' });
    if (generation !== mine) return;
    const { server } = candidate;
    const sample = url === SAMPLE || server.sample;
    const repositoryMode = !sample && server.services.includes(ProjectService.typeName);
    const agentMode = repositoryMode && server.services.includes(AgentService.typeName);
    if (!fixedAddress()) rememberAddress(text);
    // A framed copy of the website, in the Design view, may ask for a signed-out screen.
    const forced = FRAMED ? new URLSearchParams(location.hash.split('?')[1] || '').get('session') : null;
    select(repositoryMode);
    selected = candidate;
    selectServer(candidate);
    startSession(candidate);
    update((s) => {
      s.server.status = 'ready';
      s.server.sample = sample;
      s.server.repositoryMode = repositoryMode;
      s.server.agentMode = agentMode;
      s.session.status = forced || (server.signedIn ? 'in' : 'out');
    });
    ensureReading();
    onReady?.();
  } catch (e) {
    if (generation !== mine) return;
    update((s) => { s.server = { ...s.server, status: 'unreachable', error: e instanceof WrongServer ? e.message : `No LGTM Studio server answers at ${addressLabel(url)}.` }; });
  }
}

/** Starts the website: connects to the fixed or the remembered address, or asks for one. */
export function start(select: (repositoryMode: boolean) => void): void {
  selectWorkspace = select;
  const fixed = fixedAddress();
  const address = fixed ?? rememberedAddress();
  // A remote server belongs in its isolated window, even after an upgrade
  // from a desktop version that remembered it in the Personal profile.
  const external = !fixed && window.studioConnect && address !== '/' && address !== SAMPLE;
  if (address && !external) void connect(address);
  else update((s) => { s.server.status = 'ask'; });
}

/** Ends standalone discovery and reading when the website leaves its element. */
export function stop(): void {
  selectWorkspace = null;
  forgetSelection();
  if (store.state?.server.agentMode) update(clearRepositorySession);
}

/** Forgets the server, and asks for an address again. */
export function changeServer(): void {
  // A person who changes the server has chosen "Studio server", so the connection screen opens without the welcome.
  passWelcome('server');
  forgetSelection();
  rememberAddress(null);
  update((s) => {
    if (s.server.repositoryMode) clearRepositorySession(s);
    else clearMachines(s);
    s.server = { ...s.server, status: 'ask', agentMode: false, error: undefined };
  });
}

type SignInStatus = 'in' | 'rejected' | 'unavailable';

/** Signs in with the selected server and applies the result while its intent is current. */
export async function signIn(password: string, apply: (status: SignInStatus) => void): Promise<SignInStatus | 'obsolete'> {
  const server = selected;
  if (!server) return 'obsolete';
  const mine = ++authIntent;
  let status: SignInStatus;
  try {
    const { result } = await writeCookie(server.url, () => server.clients.session.signIn({ password }, { timeoutMs: credentialTimeout }));
    status = result === SignInResult.SIGNED_IN ? 'in' : 'rejected';
  } catch { status = 'unavailable'; }
  if (selected !== server || authIntent !== mine) return 'obsolete';
  if (status === 'in') {
    stopWatching();
    if (store.state.server.repositoryMode) update((s) => clearRepositorySession(s, retainDraftsFor === server));
    retainDraftsFor = null;
    startSession(server);
  }
  apply(status);
  if (selected === server && authIntent === mine) ensureReading();
  return status;
}

/** Signs out. `apply` learns whether the server confirmed that it ended the session. */
export async function signOut(apply: (confirmed: boolean) => void): Promise<void> {
  const server = selected;
  if (!server) return;
  const mine = ++authIntent;
  retainDraftsFor = null;
  stopWatching();
  if (store.state.server.repositoryMode) update((s) => {
    clearRepositorySession(s);
    s.session.status = 'out';
  });
  // The page forgets the session either way. An unconfirmed sign-out is said on Login, because the server may keep it.
  let confirmed = true;
  try {
    await writeCookie(server.url, () => server.clients.session.signOut({}, { timeoutMs: credentialTimeout }));
  } catch { confirmed = false; }
  if (selected !== server || authIntent !== mine) return;
  update(clearMachines);
  apply(confirmed);
}

// ---- the projects in worktrees ------------------------------------------------------
// The display records of a project leave out what stage 1 added to a project: its kind, its merge target, its merge, its
// archive and its line of the plan. The website reads these from the server's own record here. The records follow the
// projects watch frame by frame, and a frame that the watch does not accept is undone.
let projectRecords = new Map<string, ProjectRecord>();

/** The server's record of a project, as the projects watch last delivered it. */
export function projectRecord(id: string): ProjectRecord | undefined {
  return projectRecords.get(id);
}

const isProjectsFrame = (frame: unknown): frame is WatchProjectsResponse =>
  (frame as { $typeName?: string } | null)?.$typeName === WatchProjectsResponseSchema.typeName;

function followProjectRecords<T>(accept: (frame: T) => boolean, frame: T): void {
  if (!isProjectsFrame(frame)) {
    accept(frame);
    return;
  }
  const before = projectRecords;
  const { change } = frame;
  if (change.case === 'all') projectRecords = new Map(change.value.projects.map((p) => [p.id, p]));
  else if (change.case === 'saved') projectRecords = new Map(before).set(change.value.id, change.value);
  else if (change.case === 'removedId') (projectRecords = new Map(before)).delete(change.value);
  if (!accept(frame) && projectRecords !== before) projectRecords = before;
  else if (change.case === 'removedId') leaveDeletedProject(change.value, before.get(change.value));
}

// A deleted project leaves every list through the removed arms of the watches. A page of the project that is open moves
// to its repository, and the request keys kept for the project's calls are forgotten.
function leaveDeletedProject(id: string, record: ProjectRecord | undefined): void {
  for (const key of [...projectKeys.keys()]) if (key.split(':').includes(id)) projectKeys.delete(key);
  const route = parseRoute();
  if (route.parts[0] === 'p' && route.parts[1] === id) swap(record?.repositoryId ? '/r/' + record.repositoryId : '/projects');
}

// The display records are made again from the watches at each change, so the mark is set again each time.
// An archived project leaves the tree, and the lists that hide archived projects leave it out.
function markArchivedProjects(s: State): void {
  if (!projectRecords.size) return;
  for (const project of s.projects) {
    if (projectRecords.get(project.id)?.archived) project.archived = true;
  }
}

// A call that got no answer keeps its request key, so a second click with the same request replays it.
const projectKeys = new Map<string, string>();
async function projectCall<T>(scope: SessionScope, retained: string, call: (options: CallOptions) => Promise<T>): Promise<T> {
  scope.signal.throwIfAborted();
  const key = projectKeys.get(retained) ?? requestKey();
  projectKeys.set(retained, key);
  try {
    const reply = await call(actionOptions(scope, key, scope.signal));
    projectKeys.delete(retained);
    return reply;
  } catch (e) {
    if (!agentActionUnresolved(e)) projectKeys.delete(retained);
    expireSession(scope, e);
    throw e;
  }
}

/** Archives a work project whose agents are all final. */
export async function archiveProject(scope: SessionScope, projectId: string): Promise<ProjectRecord | undefined> {
  const reply = await projectCall(scope, 'archive:' + projectId, (options) => scope.clients.projects.archiveProject({ projectId }, options));
  return reply.project;
}

/** Changes the branch that a work project merges into. */
export async function setMergeTarget(scope: SessionScope, projectId: string, mergeTarget: string): Promise<ProjectRecord | undefined> {
  const reply = await projectCall(scope, `merge-target:${projectId}:${mergeTarget}`,
    (options) => scope.clients.projects.updateProject({ projectId, mergeTarget }, options));
  return reply.project;
}

/** Replaces the project's read-only folders. An empty list clears them. */
export async function setReadOnlyFolders(scope: SessionScope, projectId: string, paths: string[]): Promise<ProjectRecord | undefined> {
  const reply = await projectCall(scope, `read-only-folders:${projectId}:${JSON.stringify(paths)}`,
    (options) => scope.clients.projects.updateProject({ projectId, readOnlyFolders: { paths } }, options));
  return reply.project;
}

// ---- the clients of the server, which the website calls machines ---------------------
async function machineCall<T>(scope: SessionScope, call: (clients: Api['clients']) => Promise<T>): Promise<T> {
  scope.signal.throwIfAborted();
  try { return await call(scope.clients.clients); }
  catch (e) {
    if (store.state.server.repositoryMode) expireSession(scope, e);
    throw e;
  }
}

export const getClientEnrollment = (scope: SessionScope) =>
  machineCall(scope, (clients) => clients.getClientEnrollment({}, { signal: scope.signal }));
export const setClientAccess = (scope: SessionScope, address: string) =>
  machineCall(scope, (clients) => clients.setClientAccess({ address }, { signal: scope.signal }));

// `address` is the address inside the token, which the machine dials. A sample server leaves it empty.
export interface ClientToken { id: string; secret: string; expiresAt: number; address: string }
export async function createClientToken(scope: SessionScope, confirmedAddress: string, sameHost = false): Promise<ClientToken> {
  const t = await machineCall(scope, (clients) => clients.createClientToken({ confirmedAddress, sameHost }, { signal: scope.signal }));
  return { id: t.tokenId, secret: t.token, expiresAt: t.expiresAt ? timestampMs(t.expiresAt) : Date.now(), address: t.address };
}
export const revokeClientToken = (scope: SessionScope, tokenId: string) =>
  machineCall(scope, (clients) => clients.revokeClientToken({ tokenId }, { signal: scope.signal })).then(() => {}, () => {});
/** The roles of a machine (stage 2, part 11). A server without the TestService takes no roles. */
export interface ClientRoles { runsAgents: boolean; runsTests: boolean }
export const approveClient = (scope: SessionScope, id: string, name: string, roles?: ClientRoles) =>
  machineCall(scope, (clients) => clients.approveClient({ id, name, ...(roles && testsOffered() && roles) }, { signal: scope.signal })).then(() => {});
/** Sets the roles of an approved machine and its test slots, where zero means the number of processors. */
export const setClientRoles = (scope: SessionScope, id: string, roles: ClientRoles, testSlots: number) =>
  machineCall(scope, (clients) => clients.setClientRoles({ id, ...roles, testSlots }, { signal: scope.signal })).then(() => {});
export const renameClient = (scope: SessionScope, id: string, name: string) =>
  machineCall(scope, (clients) => clients.renameClient({ id, name }, { signal: scope.signal })).then(() => {});
export const scanClientHarnesses = (scope: SessionScope, id: string) =>
  machineCall(scope, (clients) => clients.scanClientHarnesses({ id }, { signal: scope.signal })).then(() => {});
export const reconnectClient = (scope: SessionScope, id: string) =>
  machineCall(scope, (clients) => clients.reconnectClient({ id }, { signal: scope.signal })).then(() => {});
export const removeClient = (scope: SessionScope, id: string) =>
  machineCall(scope, (clients) => clients.removeClient({ id }, { signal: scope.signal })).then(() => {});

// A map or a preview belongs to a project, or to the main checkout of a repository. The screens
// name the second as "repository:" and the repository's id.
const place = (id: string) => (id.startsWith('repository:') ? { projectId: '', repositoryId: id.slice(11) } : { projectId: id, repositoryId: '' });

// ---- the codebase map of a project ---------------------------------------------------
export interface MapView {
  state: 'none' | 'ready'; building: boolean; sizeBytes: number; modifiedAt: number;
  facts: { generatedAt: number; files?: number | undefined; lines?: number | undefined; parts?: number | undefined; links?: number | undefined } | null;
}
export interface MapFrame { id: string; url: string; expiresAt: number }
/** Follows one project's map until the returned function is called. */
export function watchMap(projectId: string, onChange: (map: MapView) => void, onError: (text: string) => void): () => void {
  const scope = captureSession();
  if (!scope) return () => {};
  const stop = new AbortController();
  const signal = AbortSignal.any([scope.signal, stop.signal]);
  void (async () => {
    for (let wait = 500; !signal.aborted; wait = Math.min(wait * 2, 8000)) {
      try {
        for await (const { map } of scope.clients.maps.watchMap(place(projectId), { signal })) {
          if (signal.aborted) return;
          if (!map) continue;
          wait = 500;
          const f = map.facts;
          onChange({
            state: map.state === MapState.READY ? 'ready' : 'none', building: map.building, sizeBytes: Number(map.sizeBytes), modifiedAt: map.modifiedAt ? timestampMs(map.modifiedAt) : 0,
            facts: f ? { generatedAt: f.generatedAt ? timestampMs(f.generatedAt) : 0, files: f.files, lines: f.lines, parts: f.parts, links: f.links } : null,
          });
        }
      } catch (e) {
        if (signal.aborted) return;
        onError(reason(e));
      }
      await waitForRetry(signal, wait);
    }
  })();
  return () => stop.abort();
}
export const buildMap = (projectId: string) => api().maps.buildMap(place(projectId)).then(() => {});
export async function openMap(projectId: string): Promise<MapFrame> {
  const scope = captureSession();
  if (!scope) throw new Error(t('server.sync.labels.the_website_has_no_server_yet'));
  const { frame } = await scope.clients.maps.openMap(place(projectId), { signal: scope.signal });
  scope.signal.throwIfAborted();
  if (!frame) throw new Error(t('server.sync.labels.the_server_gave_no_address'));
  return { id: frame.id, url: onServer(frame.url, scope.url), expiresAt: frame.expiresAt ? timestampMs(frame.expiresAt) : 0 };
}
export async function releaseMap(id: string): Promise<void> {
  try { await captureSession()?.clients.maps.releaseMap({ id }); } catch { /* The frame can expire on the server. */ }
}

// ---- the running product of a project -------------------------------------------------
export interface PreviewView {
  id: string; name: string; command: string; port: number; machine: string; machineId: string; branch: string;
  state: 'stopped' | 'starting' | 'running' | 'failed'; error: string; startedAt: number;
  importFailure?: ImportPreviewFailure;
}
export interface PreviewFrame { id: string; url: string; expiresAt: number }
const PREVIEW_STATES: Record<number, PreviewView['state']> = { [PreviewState.STARTING]: 'starting', [PreviewState.RUNNING]: 'running', [PreviewState.FAILED]: 'failed' };
/** Follows one project's previews until the returned function is called. */
export function watchPreviews(projectId: string, onChange: (list: PreviewView[]) => void, onError: (text: string) => void): () => void {
  const scope = captureSession();
  if (!scope) return () => {};
  const stop = new AbortController();
  const signal = AbortSignal.any([scope.signal, stop.signal]);
  void (async () => {
    while (!signal.aborted) {
      let list: Map<string, Preview> | undefined;
      try {
        for await (const { change } of scope.clients.previews.watchPreviews(place(projectId), { signal })) {
          if (signal.aborted) return;
          if (change.case === 'all') list = new Map(change.value.previews.map((p) => [p.id, p]));
          else if (!list) continue;
          else if (change.case === 'saved') list.set(change.value.id, change.value);
          else if (change.case === 'removedId') list.delete(change.value);
          else continue;
          onChange([...list.values()].map((p) => ({
            id: p.id, name: p.name, command: p.command, port: p.port, machine: p.clientName, machineId: p.clientId, branch: p.branch,
            state: PREVIEW_STATES[p.state] ?? 'stopped', importFailure: p.importFailure, error: p.error, startedAt: p.startedAt ? timestampMs(p.startedAt) : 0,
          })));
        }
      } catch (e) {
        if (signal.aborted) return;
        onError(reason(e));
      }
      await waitForRetry(signal, 2000);
    }
  })();
  return () => stop.abort();
}
export const startPreview = (id: string) => api().previews.startPreview({ id }).then(() => {});
export const stopPreview = (id: string) => api().previews.stopPreview({ id }).then(() => {});
export async function openPreview(scope: SessionScope, id: string): Promise<PreviewFrame> {
  scope.signal.throwIfAborted();
  const { frame } = await scope.clients.previews.openPreview({ id }, { signal: scope.signal });
  scope.signal.throwIfAborted();
  if (!frame) throw new Error(t('server.sync.labels.the_server_gave_no_address_for_the'));
  return { id: frame.id, url: onServer(frame.url, scope.url), expiresAt: frame.expiresAt ? timestampMs(frame.expiresAt) : 0 };
}
export async function releasePreview(scope: SessionScope, id: string): Promise<void> {
  if (!scope.isCurrent()) return;
  try { await scope.clients.previews.releasePreview({ id }, { signal: scope.signal }); } catch { /* The frame can expire on the server. */ }
}
/** Adds a preview when `id` is empty, and changes one otherwise. */
export const savePreview = (p: { id?: string; projectId: string; name: string; command: string; port: number; machineId?: string }) =>
  api().previews.savePreview({ id: p.id ?? '', ...place(p.projectId), name: p.name, command: p.command, port: p.port, clientId: p.machineId ?? '' }).then(() => {});
export const removePreview = (id: string) => api().previews.removePreview({ id }).then(() => {});
