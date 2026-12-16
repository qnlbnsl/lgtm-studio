// Files and Git of a project or a repository on the server (sprint A of the rest of the website).
//
// The website names a checkout, never a path of one. The server finds the machine and the path, and asks the machine
// for one folder, one file or one Git answer at a time. This module keeps what the pages read, per checkout, for as
// long as the session lasts, and tells the pages to draw again after each answer. Nothing here is stored on the server:
// a machine call is answered at once or fails.
//
// A call that changes a checkout carries a request key. A call that got no answer keeps its key, so the owner's second
// click sends the same request again and the server answers it from its receipt.
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import {
  CheckoutKind, ConflictChoice, DiffSide, FileEntryKind, FileKind, FileLabel, FileMark, FileService, GitMergeOutcome, GitService,
  GitRemoteOperation, GitRemoteState,
  type ArchivedFile, type Checkout, type CheckoutRef, type FileDetails, type FileEntry, type GetConflictResponse, type GetCommitResponse,
  type GitCommitInfo, type GitMergeResult, type GitStatus, type OperateGitRemoteRequest,
} from '@lgtm/api/checkouts';
import { notify } from '../lib';
import { t } from '../texts';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { captureSession, expireSession, waitForRetry, type SessionScope } from './sync';
import type { Hunk, GitLine } from '../screens/git';

export { CheckoutKind, ConflictChoice, DiffSide, FileEntryKind, FileKind, FileLabel, FileMark, GitMergeOutcome, GitRemoteOperation, GitRemoteState };
export type { ArchivedFile, Checkout, CheckoutRef, FileDetails, FileEntry, GitCommitInfo, GitStatus };

/** True when the server answers Files. */
export const filesOffered = (): boolean => offers(FileService.typeName);
/** True when the server answers Git. */
export const gitOffered = (): boolean => offers(GitService.typeName);

/** A project's checkouts, or a repository's main checkout. */
export type Place = { projectId: string } | { repositoryId: string };
export const placeKey = (place: Place): string => 'projectId' in place ? 'p:' + place.projectId : 'r:' + place.repositoryId;
/** The key of a checkout in this module and in the page's address. */
export const refKey = (ref: CheckoutRef | undefined): string =>
  ref?.place.case === 'folderId' ? 'f:' + ref.place.value : ref?.place.case === 'agentId' ? 'a:' + ref.place.value : '';
/**
 * The address of a file on the Files page. A line from 1 adds `line`, and the page then scrolls to that line and marks it.
 * Line 0 opens the whole file, with the address that such a link always had.
 */
export const filePath = (base: string, key: string, file: string, line = 0): string =>
  `${base}/files?${new URLSearchParams({ checkout: key, f: file, ...(line >= 1 && { line: String(Math.floor(line)) }) })}`;
/** The line that the address of the Files page names, from 1, or 0 when it names none. */
export const fileLine = (query: URLSearchParams): number => {
  const text = query.get('line') ?? '';
  return /^[1-9]\d{0,8}$/.test(text) ? Number(text) : 0;
};
export const commitPath = (base: string, key: string, commit: string): string =>
  `${base}/git?${new URLSearchParams({ checkout: key, commit })}`;
const refOf = (key: string): CheckoutRef['place'] =>
  key.startsWith('f:') ? { case: 'folderId', value: key.slice(2) } : { case: 'agentId', value: key.slice(2) };
const checkoutOf = (key: string) => ({ place: refOf(key) });

/** The largest text that opens in the editor, and the largest part of one read. */
export const TEXT_LIMIT = 1024 * 1024;

// ---- failures ------------------------------------------------------------------------
// The server's refusals are fixed sentences. The page shows a sentence of this list as it is, and any other failure as
// one general sentence.
const SENTENCES = new Set([
  'The machine is not connected.', 'The machine did not answer in time.', 'The machine is busy.', 'The path is not valid.',
  'The main checkout is read-only here.', 'The file changed since you opened it.', 'The file is larger than 64 MiB.',
  'The checkout has uncommitted changes.', 'The agent of this checkout is working.', 'The team cannot be integrated yet.',
  'The conflict changed.', 'The path already exists.', 'The folder changed since you opened it.', 'The file is in Git.',
]);

/** The sentence that a failed call shows. */
export function failure(error: unknown): string {
  if (error instanceof ConnectError) {
    if (error.code === Code.Unavailable) return t('checkouts.not_connected');
    if (error.code === Code.DeadlineExceeded) return t('checkouts.no_answer');
    if (SENTENCES.has(error.rawMessage)) return error.rawMessage;
    // A machine's own error kind becomes an internal error that carries the client's fixed sentence.
    if (error.code === Code.Internal && error.rawMessage && error.rawMessage.length <= 256) return error.rawMessage;
    if (error.code === Code.NotFound) return t('checkouts.not_found');
  }
  return t('checkouts.failed');
}
const isOffline = (error: unknown) => error instanceof ConnectError && error.code === Code.Unavailable;
const unanswered = (error: unknown) => !(error instanceof ConnectError) || error.code === Code.DeadlineExceeded || error.code === Code.Unavailable
  || (error.code === Code.Unknown && error.cause instanceof TypeError);
const changedSince = (error: unknown) => error instanceof ConnectError && error.code === Code.Aborted;

// ---- what the pages read --------------------------------------------------------------
export interface PlaceView { checkouts: Checkout[]; loaded: boolean; reading: boolean; error: string }
export interface FolderView { entries: FileEntry[]; truncated: boolean; loaded: boolean; reading: boolean; error: string }
export interface DiffView { loaded: boolean; binary: boolean; large: boolean; hunks: Hunk[]; error: string }
export interface CommitView { loaded: boolean; reply?: GetCommitResponse; error: string }
export interface ConflictView { loaded: boolean; reply?: GetConflictResponse; error: string; choices: (ConflictChoice | null)[] }
interface GitRemoteAttempt {
  key: string;
  body: Pick<OperateGitRemoteRequest, 'operation' | 'expectedBranch' | 'expectedHead' | 'upstream'>;
  state: GitRemoteState;
  error: string;
}

export function awaitingGitRemote(state: GitRemoteState): boolean {
  return state === GitRemoteState.PENDING || state === GitRemoteState.UNKNOWN;
}

export interface CheckoutView {
  key: string;
  /** True after a call found the machine not connected, until the machine answers again. */
  offline: boolean;
  folders: Map<string, FolderView>;
  status?: GitStatus; statusRead?: Promise<void> | undefined; statusError: string;
  commits: GitCommitInfo[]; more: boolean; historyLoaded: boolean; historyRead?: Promise<void> | undefined; historyError: string;
  details: Map<string, CommitView>;
  diffs: Map<string, DiffView>;
  /** The open merge: where it comes from, and every path that was conflicted in it. */
  merge: { from: string; paths: string[] } | null;
  conflicts: Map<string, ConflictView>;
  blockers?: string[] | undefined;
  busy: boolean;
  refreshing: boolean;
  remote?: GitRemoteAttempt;
  /** Counts the answers of status reads, so what depends on the status is read again after each one. */
  statusReads: number;
}

let owner: SessionScope | null = null;
let places = new Map<string, PlaceView>();
let views = new Map<string, CheckoutView>();
let labelFeeds = new Map<string, LabelsView>();
const keys = new Map<string, string>();

// Everything read belongs to one session. A new session starts empty.
function session(): SessionScope | null {
  const scope = captureSession();
  if (scope !== owner) {
    owner = scope; places = new Map(); views = new Map(); keys.clear();
    for (const feed of labelFeeds.values()) feed.controller.abort();
    labelFeeds = new Map();
  }
  return scope;
}

function viewOf(key: string): CheckoutView {
  let view = views.get(key);
  if (!view) {
    view = {
      key, offline: false, folders: new Map(), statusError: '', commits: [], more: false, historyLoaded: false,
      historyError: '', details: new Map(), diffs: new Map(), merge: null, conflicts: new Map(), busy: false, refreshing: false, statusReads: 0,
    };
    views.set(key, view);
  }
  return view;
}

/** The checkout's records. Reading starts nothing. */
export function checkoutView(key: string): CheckoutView { session(); return viewOf(key); }

// A read: the session's clients, and the lost machine marked on the checkout.
async function read<T>(key: string | null, call: (scope: SessionScope, options: CallOptions) => Promise<T>): Promise<T> {
  const scope = session();
  if (!scope) throw new ConnectError(t('server.checkouts.labels.the_website_has_no_session'), Code.Unauthenticated);
  try {
    const reply = await call(scope, { signal: scope.signal });
    if (key && scope === owner && viewOf(key).offline) { viewOf(key).offline = false; notify(); }
    return reply;
  } catch (error) {
    expireSession(scope, error);
    if (key && scope === owner && isOffline(error)) { viewOf(key).offline = true; notify(); }
    throw error;
  }
}

// A change: as a read, with a request key that is kept while the outcome is unknown.
async function change<T>(key: string, intent: string, call: (scope: SessionScope, options: CallOptions) => Promise<T>): Promise<T> {
  const retained = keys.get(intent) ?? requestKey();
  keys.set(intent, retained);
  try {
    const reply = await read(key, (scope) => call(scope, actionOptions(scope, retained, scope.signal)));
    keys.delete(intent);
    return reply;
  } catch (error) {
    if (!unanswered(error)) keys.delete(intent);
    throw error;
  }
}

// ---- checkouts -----------------------------------------------------------------------
/** The checkouts of a project or a repository. The first read starts the list. */
export function placeView(place: Place): PlaceView {
  session();
  const key = placeKey(place);
  let view = places.get(key);
  if (!view) { view = { checkouts: [], loaded: false, reading: false, error: '' }; places.set(key, view); void listCheckouts(place); }
  return view;
}

/** Reads the checkouts of a place again. */
export async function listCheckouts(place: Place): Promise<void> {
  session();
  const key = placeKey(place);
  const view = places.get(key) ?? { checkouts: [], loaded: false, reading: false, error: '' };
  places.set(key, view);
  if (view.reading) return;
  view.reading = true;
  try {
    const reply = await read(null, (scope, options) => scope.clients.files.listCheckouts(place, options));
    view.checkouts = reply.checkouts; view.loaded = true; view.error = '';
  } catch (error) {
    view.error = failure(error); view.loaded = true;
  } finally { view.reading = false; notify(); }
}

// The order of the mock: the project lead's worktree, its teams, its workers, and the main checkout.
const ORDER: Record<number, number> = { [CheckoutKind.PROJECT]: 0, [CheckoutKind.TEAM]: 1, [CheckoutKind.WORKER]: 2, [CheckoutKind.MAIN]: 3 };
export const ordered = (list: Checkout[]): Checkout[] => [...list].sort((a, b) => (ORDER[a.kind] ?? 4) - (ORDER[b.kind] ?? 4));

// ---- files ---------------------------------------------------------------------------
/** A folder of a checkout. The first read starts its listing. */
export function folderView(key: string, path: string): FolderView {
  const view = checkoutView(key);
  let folder = view.folders.get(path);
  if (!folder) { folder = { entries: [], truncated: false, loaded: false, reading: false, error: '' }; view.folders.set(path, folder); void listFolder(key, path); }
  return folder;
}

/** Lists a folder again. Its last listing stays on the page while it is read. */
export async function listFolder(key: string, path: string): Promise<FolderView | undefined> {
  const view = checkoutView(key);
  const folder = view.folders.get(path) ?? { entries: [], truncated: false, loaded: false, reading: false, error: '' };
  view.folders.set(path, folder);
  folder.reading = true;
  try {
    const reply = await read(key, (scope, options) => scope.clients.files.listFolder({ checkout: checkoutOf(key), path }, options));
    folder.entries = reply.entries; folder.truncated = reply.truncated; folder.error = '';
    return folder;
  } catch (error) {
    folder.error = failure(error);
    return undefined;
  } finally { folder.loaded = true; folder.reading = false; notify(); }
}

/** Lists again every folder of a checkout that the page read. */
export function refreshFolders(key: string): void {
  for (const path of checkoutView(key).folders.keys()) void listFolder(key, path);
}

/** Finds file names that contain the query. */
export async function searchFiles(key: string, query: string): Promise<{ paths: string[]; truncated: boolean }> {
  return read(key, (scope, options) => scope.clients.files.searchFiles({ checkout: checkoutOf(key), query, limit: 200 }, options));
}

/** One file as the page opened it: its details and the bytes read so far. */
export interface OpenedFile { details: FileDetails; bytes: Uint8Array; whole: boolean }

/** Reads the first part of a file, or the whole file. */
export async function readFile(key: string, path: string, whole: boolean): Promise<OpenedFile> {
  const parts: Uint8Array[] = []; let offset = 0n; let details: FileDetails | undefined; let more = true;
  while (more) {
    const reply = await read(key, (scope, options) => scope.clients.files.readFile({ checkout: checkoutOf(key), path, offset }, options));
    details ??= reply.details;
    parts.push(reply.data);
    offset += BigInt(reply.data.length);
    more = reply.more && reply.data.length > 0;
    if (!whole) break;
  }
  const size = parts.reduce((n, p) => n + p.length, 0);
  const bytes = new Uint8Array(size); let at = 0;
  for (const p of parts) { bytes.set(p, at); at += p.length; }
  return { details: details!, bytes, whole: !more };
}

/** Saves a text file over the version the owner opened. */
export async function writeFile(key: string, path: string, base: Uint8Array, text: string): Promise<Uint8Array> {
  const reply = await change(key, `write:${key}:${path}:${hex(base)}:${text.length}`,
    (scope, options) => scope.clients.files.writeFile({ checkout: checkoutOf(key), path, baseSha256: base, text }, options));
  return reply.sha256;
}

/** Creates an empty file or folder. */
export async function createEntry(key: string, path: string, kind: FileEntryKind): Promise<void> {
  await change(key, `create:${key}:${path}:${kind}`, (scope, options) => scope.clients.files.createEntry({ checkout: checkoutOf(key), path, kind }, options));
}

/** Moves a file or a folder inside its checkout. */
export async function renameEntry(key: string, from: string, to: string): Promise<void> {
  await change(key, `rename:${key}:${from}:${to}`, (scope, options) => scope.clients.files.renameEntry({ checkout: checkoutOf(key), fromPath: from, toPath: to }, options));
}

/** Deletes a file, or a folder that still holds the entries the page showed. */
export async function deleteEntry(key: string, path: string, expected: number): Promise<void> {
  await change(key, `delete:${key}:${path}`, (scope, options) => scope.clients.files.deleteEntry({ checkout: checkoutOf(key), path, expectedEntries: expected }, options));
}

export const hex = (bytes: Uint8Array): string => Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
export { changedSince };

// ---- labels on files (sprint J) ------------------------------------------------------------
// The server keeps the labels of each repository, with paths relative to the repository's root, so every checkout of
// the repository shows the same labels. A label on a folder covers everything below it. The page follows the labels
// of a repository while the session lasts.
export interface LabelsView {
  /** The labelled paths, each with its own label. */
  paths: Map<string, FileLabel>;
  /** True after the server sent every label once. */
  ready: boolean;
  controller: AbortController;
}

function pause(signal: AbortSignal, delay: number): Promise<void> {
  return new Promise((done) => {
    if (signal.aborted) { done(); return; }
    const finish = () => { clearTimeout(timer); signal.removeEventListener('abort', finish); done(); };
    const timer = setTimeout(finish, delay);
    signal.addEventListener('abort', finish, { once: true });
  });
}

// Follows the labels of one repository. A server without labels answers unimplemented, and the page then shows the
// labels that the listings carry.
async function followLabels(scope: SessionScope, repositoryId: string, feed: LabelsView): Promise<void> {
  const signal = AbortSignal.any([scope.signal, feed.controller.signal]);
  for (let wait = 500; !signal.aborted && scope.isCurrent(); wait = Math.min(wait * 2, 8000)) {
    let fresh = false;
    try {
      for await (const { change } of scope.clients.files.watchFileLabels({ repositoryId }, { signal })) {
        if (signal.aborted || labelFeeds.get(repositoryId) !== feed) return;
        if (change.case === 'all') { feed.paths = new Map(change.value.paths.map((p) => [p.path, p.label])); feed.ready = true; fresh = true; }
        else if (!fresh) continue;
        else if (change.case === 'saved') {
          if (change.value.label === FileLabel.UNSPECIFIED) feed.paths.delete(change.value.path);
          else feed.paths.set(change.value.path, change.value.label);
        } else if (change.case === 'removedId') feed.paths.delete(change.value);
        wait = 500;
        notify();
      }
    } catch (error) {
      if (signal.aborted || expireSession(scope, error)) return;
      if (error instanceof ConnectError && error.code === Code.Unimplemented) return;
    }
    if (labelFeeds.get(repositoryId) !== feed) return;
    await pause(signal, wait);
  }
}

/** The labels of a repository. The first read starts following them. */
export function labelsView(repositoryId: string): LabelsView | undefined {
  const scope = session();
  if (!scope || !repositoryId) return undefined;
  let feed = labelFeeds.get(repositoryId);
  if (!feed) {
    feed = { paths: new Map(), ready: false, controller: new AbortController() };
    labelFeeds.set(repositoryId, feed);
    void followLabels(scope, repositoryId, feed);
  }
  return feed;
}

/** The label that covers a path, and the labelled path it comes from: the path itself or a folder above it. */
export interface PathLabel { label: FileLabel; from: string }
export function labelOf(view: LabelsView | undefined, path: string): PathLabel | undefined {
  if (!view) return undefined;
  for (let at = path; at; at = at.includes('/') ? at.slice(0, at.lastIndexOf('/')) : '') {
    const label = view.paths.get(at);
    if (label) return { label, from: at };
  }
  return undefined;
}

/**
 * Labels a path of a repository, or removes its label with FileLabel.UNSPECIFIED. `key` is the checkout the owner
 * chose the path in. The page shows the new label at once, and the watch confirms it.
 */
export async function setFileLabel(key: string, repositoryId: string, path: string, label: FileLabel): Promise<void> {
  await change(key, `label:${repositoryId}:${path}:${label}`,
    (scope, options) => scope.clients.files.setFileLabel({ repositoryId, path, label }, options));
  const feed = labelFeeds.get(repositoryId);
  if (feed) { if (label === FileLabel.UNSPECIFIED) feed.paths.delete(path); else feed.paths.set(path, label); }
  notify();
  void listFolder(key, parentOf(path));
}

/** Lists the archived scratch files of a repository on the machine of its main checkout. */
export async function listArchive(key: string): Promise<ArchivedFile[]> {
  const reply = await read(key, (scope, options) => scope.clients.files.listArchive({ checkout: checkoutOf(key) }, options));
  return reply.files;
}

/** Moves an archived scratch file back to its path. */
export async function restoreArchived(key: string, path: string): Promise<void> {
  await change(key, `restore:${key}:${path}`, (scope, options) => scope.clients.files.restoreArchived({ checkout: checkoutOf(key), path }, options));
  for (const view of views.values()) refreshFolders(view.key);
}

const parentOf = (path: string) => path.split('/').slice(0, -1).join('/');

// ---- Git -----------------------------------------------------------------------------
/** Reads a checkout's status, and its merge's conflicted files when one is open. */
export function loadStatus(key: string): Promise<void> {
  const view = checkoutView(key);
  return view.statusRead ??= readStatus(key, view).finally(() => { view.statusRead = undefined; notify(); });
}

async function readStatus(key: string, view: CheckoutView): Promise<void> {
  try {
    const reply = await read(key, (scope, options) => scope.clients.git.getGitStatus({ checkout: checkoutOf(key) }, options));
    const before = view.status;
    view.status = reply.status; view.statusError = ''; view.statusReads++;
    const merge = reply.status?.merge;
    if (!merge) view.merge = null;
    else {
      const paths = view.merge?.from === merge.fromRef ? view.merge.paths : [];
      view.merge = { from: merge.fromRef, paths: [...paths, ...merge.conflicted.filter((p) => !paths.includes(p))] };
    }
    // Another head or other changes make the diffs that were read stale.
    if (!before || before.head !== reply.status?.head || JSON.stringify(before.changes) !== JSON.stringify(reply.status?.changes)) view.diffs = new Map();
  } catch (error) {
    view.statusError = failure(error);
  }
}

/** Reads the newest commits, or the next ones after the last that the page holds. */
export function loadHistory(key: string, next = false): Promise<void> {
  const view = checkoutView(key);
  if (view.historyRead) return view.historyRead;
  view.historyRead = readHistory(key, view, next).finally(() => { view.historyRead = undefined; notify(); });
  notify();
  return view.historyRead;
}

async function readHistory(key: string, view: CheckoutView, next: boolean): Promise<void> {
  const after = next ? view.commits[view.commits.length - 1]?.hash : undefined;
  try {
    const reply = await read(key, (scope, options) => scope.clients.git.listCommits({ checkout: checkoutOf(key), ...(after && { after }), limit: 30 }, options));
    view.commits = next ? [...view.commits, ...reply.commits.filter((c) => !view.commits.some((k) => k.hash === c.hash))] : reply.commits;
    view.more = reply.more; view.historyLoaded = true; view.historyError = '';
  } catch (error) {
    view.historyError = failure(error); view.historyLoaded = true;
  }
}

/** Reads the checkout again even when a background read started before the refresh. */
export async function refreshGit(key: string): Promise<void> {
  const scope = session();
  const view = viewOf(key);
  if (!scope || view.refreshing) return;
  view.refreshing = true;
  notify();
  try {
    await Promise.all([view.statusRead, view.historyRead]);
    if (!scope.isCurrent()) return;
    const diffs = view.diffs;
    await Promise.all([loadStatus(key), loadHistory(key)]);
    // Status may leave an unchanged list of paths even though the selected patch changed.
    if (view.diffs === diffs) view.diffs = new Map();
  } finally {
    view.refreshing = false;
    notify();
  }
}

/** Starts a remote operation with the branch, head and destination rendered on the page. */
export function operateGitRemote(key: string, operation: GitRemoteOperation, shown: GitStatus): void {
  const scope = session();
  const view = viewOf(key);
  if (!scope || !shown.branch || !shown.head || !shown.upstream?.remote || !shown.upstream.ref ||
      view.offline || view.busy || view.refreshing || (view.remote && awaitingGitRemote(view.remote.state))) return;
  view.remote = {
    key: requestKey(),
    body: { operation, expectedBranch: shown.branch, expectedHead: shown.head, upstream: shown.upstream },
    state: GitRemoteState.PENDING, error: '',
  };
  void settleGitRemote(scope, view, view.remote, false);
}

/** Reads the receipt by replaying the original request and its key. */
export function checkGitRemote(key: string): void {
  const scope = session();
  const view = viewOf(key);
  const attempt = view.remote;
  if (!scope || !attempt || !awaitingGitRemote(attempt.state) || view.offline || view.busy || view.refreshing) return;
  void settleGitRemote(scope, view, attempt, true);
}

async function settleGitRemote(scope: SessionScope, view: CheckoutView, attempt: GitRemoteAttempt, checking: boolean): Promise<void> {
  view.busy = true;
  attempt.error = '';
  notify();
  try {
    for (const delay of [0, 500, 1000, 2000, 4000]) {
      if (delay) await waitForRetry(scope.signal, delay);
      if (!scope.isCurrent()) return;
      const reply = await read(view.key, (current) => current.clients.git.operateGitRemote(
        { checkout: checkoutOf(view.key), ...attempt.body },
        { ...actionOptions(current, attempt.key, current.signal), timeoutMs: 30_000 },
      ));
      attempt.state = reply.state === GitRemoteState.UNSPECIFIED ? GitRemoteState.UNKNOWN : reply.state;
      attempt.error = reply.failure;
      notify();
      if (attempt.state !== GitRemoteState.PENDING) break;
      checking = true;
    }
  } catch (error) {
    // A refusal to check an existing receipt cannot settle the original write.
    attempt.state = checking || unanswered(error) || (error instanceof ConnectError && error.code === Code.Canceled)
      ? GitRemoteState.UNKNOWN : GitRemoteState.FAILED;
    attempt.error = failure(error);
  } finally {
    if (scope.isCurrent() && !awaitingGitRemote(attempt.state)) await refreshGit(view.key);
    view.busy = false;
    notify();
  }
}

/** Reads one commit's message and files, once. */
export function wantCommit(key: string, hash: string): void {
  const view = checkoutView(key);
  if (view.details.has(hash)) return;
  const detail: CommitView = { loaded: false, error: '' };
  view.details.set(hash, detail);
  void read(key, (scope, options) => scope.clients.git.getCommit({ checkout: checkoutOf(key), commit: hash }, options))
    .then((reply) => { detail.reply = reply; }, (error) => { detail.error = failure(error); })
    .finally(() => { detail.loaded = true; notify(); });
}

export const diffKey = (path: string, side: DiffSide, commit?: string) => `${side}:${commit ?? ''}:${path}`;

/** Reads one file's patch, once. */
export function wantDiff(key: string, path: string, side: DiffSide, commit?: string): void {
  const view = checkoutView(key);
  const id = diffKey(path, side, commit);
  if (view.diffs.has(id)) return;
  const diff: DiffView = { loaded: false, binary: false, large: false, hunks: [], error: '' };
  view.diffs.set(id, diff);
  void read(key, (scope, options) => scope.clients.git.getGitDiff({ checkout: checkoutOf(key), path, side, ...(commit && { commit }), context: 3 }, options))
    .then((reply) => { diff.binary = reply.binary; diff.large = reply.large; diff.hunks = parsePatch(reply.patch); }, (error) => { diff.error = failure(error); })
    .finally(() => { diff.loaded = true; notify(); });
}

/** Reads one conflicted file in parts, once until it changes. */
export function wantConflict(key: string, path: string): void {
  const view = checkoutView(key);
  if (view.conflicts.has(path)) return;
  const conflict: ConflictView = { loaded: false, error: '', choices: [] };
  view.conflicts.set(path, conflict);
  void read(key, (scope, options) => scope.clients.git.getConflict({ checkout: checkoutOf(key), path }, options))
    .then((reply) => {
      conflict.reply = reply;
      conflict.choices = reply.parts.filter((p) => p.part.case === 'block').map(() => null);
    }, (error) => { conflict.error = failure(error); })
    .finally(() => { conflict.loaded = true; notify(); });
}

/** Sets the owner's choice for one block of a conflicted file. The page keeps it until the file is marked resolved. */
export function chooseBlock(key: string, path: string, block: number, choice: ConflictChoice | null): void {
  const conflict = checkoutView(key).conflicts.get(path);
  if (!conflict) return;
  conflict.choices[block] = choice;
  notify();
}

/** Reads what blocks the integration of a team. */
export async function checkIntegration(key: string, teamId: string): Promise<void> {
  const view = checkoutView(key);
  try {
    const reply = await read(null, (scope, options) => scope.clients.git.checkIntegration({ teamId }, options));
    view.blockers = reply.blockers;
  } catch (error) {
    view.blockers = [failure(error)];
  } finally { notify(); }
}

// Every change ends with a fresh status, and with fresh history and folders where the page read them.
async function changeGit<T>(key: string, intent: string, call: (scope: SessionScope, options: CallOptions) => Promise<T>): Promise<T> {
  const view = checkoutView(key);
  view.busy = true; notify();
  try {
    return await change(key, intent, call);
  } finally {
    view.busy = false;
    view.diffs = new Map(); view.conflicts = new Map();
    await loadStatus(key);
    if (view.historyLoaded) void loadHistory(key);
    refreshFolders(key);
  }
}

export async function stageFiles(key: string, paths: string[], all: boolean, unstage: boolean): Promise<void> {
  await changeGit(key, `stage:${key}:${unstage}:${all}:${paths.join('\0')}`,
    (scope, options) => scope.clients.git.stageFiles({ checkout: checkoutOf(key), paths, all, unstage }, options));
}

export async function discardChanges(key: string, paths: string[], all: boolean): Promise<void> {
  await changeGit(key, `discard:${key}:${all}:${paths.join('\0')}`,
    (scope, options) => scope.clients.git.discardChanges({ checkout: checkoutOf(key), paths, all }, options));
}

/** Commits the staged changes, or only the named paths. */
export async function commitChanges(key: string, message: string, onlyPaths: string[] = []): Promise<string> {
  const reply = await changeGit(key, `commit:${key}:${message}:${onlyPaths.join('\0')}`,
    (scope, options) => scope.clients.git.commitChanges({ checkout: checkoutOf(key), message, onlyPaths }, options));
  return reply.commit;
}

export async function updateFromBase(key: string): Promise<GitMergeResult | undefined> {
  const reply = await changeGit(key, `update:${key}`, (scope, options) => scope.clients.git.updateFromBase({ checkout: checkoutOf(key) }, options));
  return reply.result;
}

/** Integrates a team's branch. The merge happens in the project lead's worktree, `into`. */
export async function integrateTeam(key: string, teamId: string, into: string | undefined): Promise<GitMergeResult | undefined> {
  try {
    const reply = await changeGit(key, `integrate:${teamId}`, (scope, options) => scope.clients.git.integrateTeam({ teamId }, options));
    return reply.result;
  } finally {
    void checkIntegration(key, teamId);
    if (into) void loadStatus(into);
  }
}

/** Writes the result of the owner's choices and stages the file, or stages the file as it is. */
export async function resolveConflict(key: string, path: string): Promise<void> {
  const conflict = checkoutView(key).conflicts.get(path);
  const reply = conflict?.reply;
  const markOnly = !reply || reply.tooLarge || !conflict.choices.length;
  const choices = markOnly ? [] : conflict.choices.map((c) => c ?? ConflictChoice.UNSPECIFIED);
  await changeGit(key, `resolve:${key}:${path}:${hex(reply?.fingerprint ?? new Uint8Array())}:${choices.join(',')}`,
    (scope, options) => scope.clients.git.resolveConflict({ checkout: checkoutOf(key), path, fingerprint: reply?.fingerprint ?? new Uint8Array(), choices, markOnly }, options));
}

/** Commits the merge, or aborts it. */
export async function finishMerge(key: string, abort: boolean): Promise<void> {
  await changeGit(key, `finish:${key}:${abort}`, (scope, options) => scope.clients.git.finishMerge({ checkout: checkoutOf(key), abort }, options));
  if (abort) checkoutView(key).merge = null;
}

// ---- reading a patch -------------------------------------------------------------------
/** Turns a unified patch of Git into the hunks that the Git view draws. */
export function parsePatch(patch: string): Hunk[] {
  const hunks: Hunk[] = []; let hunk: Hunk | null = null; let o = 0; let n = 0;
  for (const raw of patch.split('\n')) {
    const head = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@ ?(.*)$/.exec(raw);
    if (head) {
      o = Number(head[1]); n = Number(head[3]);
      hunk = { oldStart: o, newStart: n, oldCount: Number(head[2] ?? 1), newCount: Number(head[4] ?? 1), label: head[5] ?? '', lines: [] };
      hunks.push(hunk);
      continue;
    }
    if (!hunk || raw.startsWith('\\')) continue;
    const mark = raw[0];
    let line: GitLine;
    if (mark === '+') line = { t: 'add', n: n++, text: raw.slice(1) };
    else if (mark === '-') line = { t: 'del', o: o++, text: raw.slice(1) };
    else if (mark === ' ') line = { t: 'ctx', o: o++, n: n++, text: raw.slice(1) };
    else continue;
    hunk.lines.push(line);
  }
  return hunks;
}

/** The time of a commit in milliseconds. */
export const commitTime = (commit: GitCommitInfo): number => commit.authorTime ? timestampMs(commit.authorTime) : 0;
