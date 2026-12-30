// The Architecture of a repository on the server.
//
// The owner decided on 2026-12-15 that Architecture opens on demand. This module therefore starts nothing by itself.
// `watchArchitecture` only follows the saved state of one repository. An analysis starts in `startAnalysis`, and the
// page calls that function only when a person presses Start, Retry or Refresh.
//
// A saved graph is too large to send whole, so the page reads it in parts: the graph's lists once, one board for each
// place, one item for the details panel and one connection for a link. `graphReader` keeps every answer for as long
// as the session lasts, under the identifier of its graph. A new graph has a new identifier and so a new reader.
//
// A call that changes something carries a request key. A call that got no answer keeps its key, so a second click
// sends the same request again and the server answers it from its receipt.
import { create } from '@bufbuild/protobuf';
import type { CallOptions } from '@connectrpc/connect';
import {
  ArchitectureExportFormat, ArchitectureJobState, ArchitectureService, ArchitectureStateSchema, type ImportDiscoveryDecision,
  type ArchitectureBoard, type ArchitectureCorrection, type ArchitectureEstimate, type GetArchitectureConnectionResponse,
  type ArchitectureFlow, type ArchitectureGraph, type ArchitectureHit, type ArchitectureItem, type ArchitectureItemKind,
  type ArchitectureJob, type ArchitectureLinkKind, type ArchitectureState, type ArchitectureSystem, type ArchitectureStatus, type AskArchitectureResponse,
  type ArchitectureBlueprint, type ArchitectureCorrectionSchema, type StartArchitectureAnalysisResponse, type StartArchitectureBlueprintResponse, type StartArchitectureReviewResponse,
} from '@lgtm/api/architecture';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { ChatScope, type Chat } from '@lgtm/api/chats';
import type { Checkout, CheckoutRef } from '@lgtm/api/checkouts';
import { actionOptions, requestKey } from './agent-actions';
import { agentActionUnresolved } from './agent-copy';
import { offers } from './api';
import { filePath, refKey } from './checkouts';
import { expireSession, reason, waitForRetry, type SessionScope } from './sync';

export { ArchitectureExportFormat, ArchitectureJobState };

/** True when the server answers Architecture. */
export const architectureOffered = (): boolean => offers(ArchitectureService.typeName);

/** True while the job runs. */
export const jobRunning = (job: ArchitectureJob | undefined): boolean => job?.state === ArchitectureJobState.RUNNING;

// ---- the watch -------------------------------------------------------------------------------------

/**
 * Follows the Architecture state of one repository until the returned function is called.
 * It is the only call that opening the page makes, and it starts no analysis.
 */
export function watchArchitecture(
  scope: SessionScope, repositoryId: string, onState: (state: ArchitectureState) => void, onError: (text: string) => void,
): () => void {
  const stop = new AbortController();
  const signal = AbortSignal.any([scope.signal, stop.signal]);
  void (async () => {
    for (let wait = 500; !signal.aborted && scope.isCurrent(); wait = Math.min(wait * 2, 8000)) {
      // A reconnect waits for its first message, so a change never lands on a state of an older connection.
      let listed = false;
      try {
        for await (const { change } of scope.clients.architecture.watchArchitecture({ repositoryId }, { signal })) {
          if (signal.aborted) return;
          if (change.case === 'all') {
            listed = true;
            const states = change.value.states;
            onState(states.find((state) => state.repositoryId === repositoryId) ?? states[0] ?? create(ArchitectureStateSchema, { repositoryId }));
          } else if (change.case === 'saved' && listed) onState(change.value);
          else continue;
          wait = 500;
        }
      } catch (error) {
        if (signal.aborted || expireSession(scope, error)) return;
        onError(reason(error));
      }
      await waitForRetry(signal, wait);
    }
  })();
  return () => stop.abort();
}

// ---- calls that change something -------------------------------------------------------------------

const sessionKeys = new WeakMap<SessionScope, Map<string, string>>();

/** Sends one changing call under the request key of its intent, and returns the answer. */
async function keyed<T>(scope: SessionScope, intent: string, call: (options: CallOptions) => Promise<T>): Promise<T> {
  let keys = sessionKeys.get(scope);
  if (!keys) sessionKeys.set(scope, keys = new Map());
  const key = keys.get(intent) ?? requestKey();
  keys.set(intent, key);
  try {
    const reply = await call({ ...actionOptions(scope, key, scope.signal), timeoutMs: 30_000 });
    if (keys.get(intent) === key) keys.delete(intent);
    return reply;
  } catch (error) {
    if (keys.get(intent) === key && !agentActionUnresolved(error)) keys.delete(intent);
    expireSession(scope, error);
    throw error;
  }
}

/** What a person chose for one analysis. The account fields are empty for a scan without the agent. */
export interface AnalysisChoice {
  checkout: CheckoutRef | undefined;
  useAgent: boolean;
  refresh: boolean;
  harness: string;
  signInId: string;
  modelId: string;
  effortId: string;
  /** True runs the agent again on what the ended job kept: its scan, or its graph with missing descriptions. */
  retry?: boolean;
}

/** Tries a part of an import's discovery again, or lets the import go on without its result. The attempt is the run that the owner sees. */
export async function decideDiscovery(scope: SessionScope, projectId: string, part: string, decision: ImportDiscoveryDecision, attempt: string): Promise<void> {
  await keyed(scope, 'import-part:' + JSON.stringify([projectId, part, decision, attempt]),
    (options) => scope.clients.architecture.decideImportDiscovery({ projectId, part, decision, attempt }, options));
}

/** The choices of a job that ended, so that Retry asks for the same analysis. */
export function choiceOfJob(job: ArchitectureJob): AnalysisChoice {
  return {
    checkout: job.checkout, useAgent: job.useAgent, refresh: job.refresh,
    harness: job.harness, signInId: job.signInId, modelId: job.modelId, effortId: job.effortId,
    retry: job.retryAvailable,
  };
}

/** The request that a choice sends. A scan alone never names an account. */
export function startRequest(repositoryId: string, choice: AnalysisChoice) {
  const { checkout, useAgent, refresh } = choice;
  return {
    repositoryId, checkout, useAgent, refresh,
    harness: useAgent ? choice.harness : '', signInId: useAgent ? choice.signInId : '',
    modelId: useAgent ? choice.modelId : '', effortId: useAgent ? choice.effortId : '',
    retry: useAgent && !!choice.retry,
  };
}

/**
 * Starts the one job of a repository. The page calls it only after a person pressed Start, Retry or Refresh.
 * When a job already runs, the server starts nothing and the answer holds that job.
 */
export function startAnalysis(scope: SessionScope, repositoryId: string, choice: AnalysisChoice): Promise<StartArchitectureAnalysisResponse> {
  const request = startRequest(repositoryId, choice);
  const intent = 'start:' + JSON.stringify([repositoryId, refKey(choice.checkout), request.useAgent, request.refresh, request.harness, request.signInId, request.modelId, request.effortId, request.retry]);
  return keyed(scope, intent, (options) => scope.clients.architecture.startArchitectureAnalysis(request, options));
}

/**
 * What a person gave for one blueprint: a specification, pasted or read from a file of the checkout, or a change of the
 * newest blueprint. The checkout only names the client whose agent plans. The agent reads the specification and nothing else.
 */
export interface BlueprintChoice {
  checkout: CheckoutRef | undefined;
  harness: string;
  signInId: string;
  modelId: string;
  effortId: string;
  /** The text of the specification. Empty for a change. */
  specification: string;
  /** The path in the checkout that the specification was read from. Empty for pasted text and for a change. */
  specificationPath: string;
  /** The change of the newest blueprint. Empty for a new blueprint. */
  change: string;
}

/** The most bytes of a specification and of a change, as the server accepts them. */
export const SPECIFICATION_LIMIT = 16_000;
export const CHANGE_LIMIT = 2_000;

/**
 * Plans a blueprint, or changes the newest one. The page calls it only after a person pressed its button.
 * A blueprint is kept apart from the scanned map and never replaces it. When a job already runs, the server starts nothing.
 */
export function startBlueprint(scope: SessionScope, repositoryId: string, choice: BlueprintChoice): Promise<StartArchitectureBlueprintResponse> {
  const request = { repositoryId, ...choice };
  const intent = 'blueprint:' + JSON.stringify([repositoryId, refKey(choice.checkout), choice.harness, choice.signInId, choice.modelId, choice.effortId,
    choice.specification, choice.specificationPath, choice.change]);
  return keyed(scope, intent, (options) => scope.clients.architecture.startArchitectureBlueprint(request, options));
}

/**
 * Asks for a design review of the version of the blueprint that the page shows. The page calls it only after a person
 * pressed its button. The agent reads that version and its specification, never the checkout. While another job runs,
 * the server refuses the review.
 */
export function startReview(scope: SessionScope, repositoryId: string, version: number, choice: Omit<BlueprintChoice, 'specification' | 'specificationPath' | 'change'>): Promise<StartArchitectureReviewResponse> {
  const request = { repositoryId, version, checkout: choice.checkout, harness: choice.harness, signInId: choice.signInId, modelId: choice.modelId, effortId: choice.effortId };
  const intent = 'review:' + JSON.stringify([repositoryId, version, refKey(choice.checkout), choice.harness, choice.signInId, choice.modelId, choice.effortId]);
  return keyed(scope, intent, (options) => scope.clients.architecture.startArchitectureReview(request, options));
}

/** Returns the blueprint to the version before the newest. */
export async function undoBlueprint(scope: SessionScope, repositoryId: string, version: number): Promise<ArchitectureBlueprint | undefined> {
  return (await keyed(scope, 'undo-blueprint:' + JSON.stringify([repositoryId, version]),
    (options) => scope.clients.architecture.undoArchitectureBlueprint({ repositoryId }, options))).blueprint;
}

/** Stops a running job. The saved graph stays as it was. */
export async function cancelAnalysis(scope: SessionScope, jobId: string): Promise<ArchitectureJob | undefined> {
  return (await keyed(scope, 'cancel:' + jobId, (options) => scope.clients.architecture.cancelArchitectureAnalysis({ jobId }, options))).job;
}

/** Lets the leads and builders of the repository's teams read its newest saved map, or stops them. */
export async function setMapForAgents(scope: SessionScope, repositoryId: string, on: boolean): Promise<void> {
  await keyed(scope, 'map-for-agents:' + JSON.stringify([repositoryId, on]),
    (options) => scope.clients.architecture.setArchitectureMapForAgents({ repositoryId, on }, options));
}

/** Saves a correction of the person. An empty identifier makes a new one. */
export async function saveCorrection(
  scope: SessionScope, repositoryId: string, correction: MessageInitShape<typeof ArchitectureCorrectionSchema>,
): Promise<ArchitectureCorrection | undefined> {
  const intent = 'correct:' + JSON.stringify([repositoryId, correction.id, correction.kind, correction.itemId, correction.toItemId, correction.text, correction.status, correction.linkKind,
    correction.steps?.map((step) => [step.itemId, step.note]), correction.flowId, correction.step, correction.title]);
  const reply = await keyed(scope, intent, (options) => scope.clients.architecture.saveArchitectureCorrection({ repositoryId, correction }, options));
  forgetGraphs(scope);
  return reply.correction;
}

/** Removes a correction. */
export async function removeCorrection(scope: SessionScope, repositoryId: string, correctionId: string): Promise<void> {
  await keyed(scope, 'uncorrect:' + correctionId, (options) => scope.clients.architecture.removeArchitectureCorrection({ repositoryId, correctionId }, options));
  forgetGraphs(scope);
}

/** A question for the dedicated conversation. The account is needed only before the conversation exists. */
export interface Question {
  repositoryId: string;
  text: string;
  itemIds: string[];
  graphId: string;
  harness?: string;
  signInId?: string;
  modelId?: string;
  effortId?: string;
}

/** The largest question, in bytes, and the most items a question can name. */
export const QUESTION_BYTES = 8000;
export const QUESTION_ITEMS = 12;

/** Sends a question to the dedicated conversation, and returns the conversation. The answer arrives on the watch. */
export function askArchitecture(scope: SessionScope, question: Question): Promise<AskArchitectureResponse> {
  const request = { ...question, itemIds: question.itemIds.slice(0, QUESTION_ITEMS) };
  return keyed(scope, 'ask:' + JSON.stringify([request.repositoryId, request.graphId, request.text, request.itemIds]),
    (options) => scope.clients.architecture.askArchitecture(request, options));
}

// ---- calls that only read --------------------------------------------------------------------------

const reading = (scope: SessionScope, signal?: AbortSignal): CallOptions =>
  ({ signal: signal ? AbortSignal.any([scope.signal, signal]) : scope.signal, timeoutMs: 30_000 });

/** Measures one checkout before an analysis. It reads no file content and starts nothing. */
export async function estimateAnalysis(scope: SessionScope, repositoryId: string, checkout: CheckoutRef, signal?: AbortSignal): Promise<ArchitectureEstimate | undefined> {
  return (await scope.clients.architecture.estimateArchitectureAnalysis({ repositoryId, checkout }, reading(scope, signal))).estimate;
}

/**
 * Reads the newest saved graphs of several repositories side by side, with the inferred links between them. The first
 * repository is the one whose page asks. It starts no analysis: a repository without a saved graph comes back missing.
 */
export async function readSystem(scope: SessionScope, repositoryIds: readonly string[], signal?: AbortSignal): Promise<ArchitectureSystem | undefined> {
  return (await scope.clients.architecture.getArchitectureSystem({ repositoryIds: [...repositoryIds] }, reading(scope, signal))).system;
}

/**
 * The checkouts that an analysis can scan: the saved folders of the repository.
 * A worktree of an agent is left out, because the contract accepts a saved folder only.
 */
export async function scanCheckouts(scope: SessionScope, repositoryId: string, signal?: AbortSignal): Promise<Checkout[]> {
  const { checkouts } = await scope.clients.files.listCheckouts({ projectId: '', repositoryId }, reading(scope, signal));
  return checkouts.filter((checkout) => checkout.ref?.place.case === 'folderId');
}

/** The dedicated conversation of a repository, or nothing before the first agent step or question. */
export async function architectureChat(scope: SessionScope, repositoryId: string, chatId: string, signal?: AbortSignal): Promise<Chat | undefined> {
  const { chats } = await scope.clients.chats.listChats({ scope: ChatScope.GLOBAL, architectureRepositoryId: repositoryId }, reading(scope, signal));
  return chats.find((chat) => chat.id === chatId) ?? chats[0];
}

/** What an exported page holds besides the map, the search and the tour. */
export interface ExportContents { flows: boolean; notes: boolean; recentWork: boolean; health: boolean }

/** One exported graph as a file. */
export interface ExportedFile { fileName: string; mediaType: string; parts: Uint8Array[] }

/** Reads the whole export stream. The first part names the file. */
export async function exportArchitecture(
  scope: SessionScope, graphId: string, format: ArchitectureExportFormat, signal?: AbortSignal, contents?: ExportContents,
): Promise<ExportedFile> {
  const file: ExportedFile = { fileName: '', mediaType: '', parts: [] };
  const options: CallOptions = { signal: signal ? AbortSignal.any([scope.signal, signal]) : scope.signal };
  for await (const part of scope.clients.architecture.exportArchitecture({ graphId, format, ...(contents && { contents }) }, options)) {
    if (!file.fileName && part.fileName) file.fileName = part.fileName;
    if (!file.mediaType && part.mediaType) file.mediaType = part.mediaType;
    if (part.data.length) file.parts.push(part.data);
  }
  return file;
}

/** What one board request names. */
export interface BoardQuery {
  itemId: string;
  page: number;
  /** The items of a focused board. Empty for the board of `itemId`. */
  itemIds?: readonly string[] | undefined;
  /** The ordered inventory of files and folders to locate on this board. */
  componentPaths?: string[];
  /** The watched correction version only identifies cached boards. */
  correctionsVersion?: bigint;
  hiddenKinds: ArchitectureLinkKind[];
  hiddenStatuses: ArchitectureStatus[];
}
const boardKey = (query: BoardQuery) => JSON.stringify([query.itemId, query.page, [...query.hiddenKinds].sort(), [...query.hiddenStatuses].sort(), query.itemIds ?? [], query.componentPaths ?? [], query.correctionsVersion?.toString()]);

/** The results of one search. */
export interface SearchResult { hits: ArchitectureHit[]; total: number }

/** Reads one saved graph in parts, and keeps each answer. */
export interface GraphReader {
  readonly graphId: string;
  /** The lists of the graph. The server is asked once for each graph. */
  graph(repositoryId: string): Promise<ArchitectureGraph>;
  /** A board that was already read, without a call. */
  boardNow(query: BoardQuery): ArchitectureBoard | undefined;
  board(query: BoardQuery, signal?: AbortSignal): Promise<ArchitectureBoard>;
  item(itemId: string, signal?: AbortSignal): Promise<ArchitectureItem>;
  /** One page of the single connections behind a link. A page holds at most 50. */
  connection(from: string, to: string, page: number, signal?: AbortSignal): Promise<GetArchitectureConnectionResponse>;
  search(query: string, kinds: ArchitectureItemKind[], signal?: AbortSignal): Promise<SearchResult>;
  /** A path between two items, or nothing when no connections join them. */
  trace(from: string, to: string, signal?: AbortSignal): Promise<ArchitectureFlow | undefined>;
}

function openReader(scope: SessionScope, graphId: string): GraphReader {
  const client = scope.clients.architecture;
  let graph: Promise<ArchitectureGraph> | undefined;
  const boards = new Map<string, ArchitectureBoard>();
  const items = new Map<string, ArchitectureItem>();
  const connections = new Map<string, GetArchitectureConnectionResponse>();
  const traces = new Map<string, ArchitectureFlow | undefined>();
  // An answer is kept only when it arrived. A failed or cancelled call is asked again.
  async function kept<T>(cache: Map<string, T>, key: string, read: () => Promise<T>): Promise<T> {
    if (cache.has(key)) return cache.get(key)!;
    const value = await read();
    cache.set(key, value);
    return value;
  }
  return {
    graphId,
    graph(repositoryId) {
      if (!graph) {
        const call = client.getArchitectureGraph({ repositoryId, graphId }, reading(scope)).then((reply) => {
          if (!reply.graph) throw new Error(reason(undefined));
          return reply.graph;
        });
        graph = call;
        call.catch(() => { if (graph === call) graph = undefined; });
      }
      return graph;
    },
    boardNow: (query) => boards.get(boardKey(query)),
    board: (query, signal) => kept(boards, boardKey(query), async () => {
      const { itemIds, correctionsVersion: _version, ...rest } = query;
      const { board } = await client.getArchitectureBoard({ graphId, ...rest, ...(itemIds?.length && { itemIds: [...itemIds] }) }, reading(scope, signal));
      if (!board) throw new Error(reason(undefined));
      return board;
    }),
    item: (itemId, signal) => kept(items, itemId, async () => {
      const { item } = await client.getArchitectureItem({ graphId, itemId }, reading(scope, signal));
      if (!item) throw new Error(reason(undefined));
      return item;
    }),
    connection: (from, to, page, signal) => kept(connections, JSON.stringify([from, to, page]),
      () => client.getArchitectureConnection({ graphId, from, to, page }, reading(scope, signal))),
    async search(query, kinds, signal) {
      const reply = await client.searchArchitecture({ graphId, query, kinds }, reading(scope, signal));
      return { hits: reply.hits, total: reply.total };
    },
    trace: (from, to, signal) => kept(traces, JSON.stringify([from, to]), async () =>
      (await client.traceArchitecturePath({ graphId, from, to }, reading(scope, signal))).flow),
  };
}

const readers = new WeakMap<SessionScope, Map<string, { reader: GraphReader; version: bigint }>>();

/**
 * The reader of one graph. Every caller of a session shares it. A caller that watches the repository gives its
 * corrections version, which grows with each correction and each batch of descriptions. A newer one opens a new reader.
 */
export function graphReader(scope: SessionScope, graphId: string, version = 0n): GraphReader {
  let open = readers.get(scope);
  if (!open) readers.set(scope, open = new Map());
  let held = open.get(graphId);
  if (!held || held.version < version) open.set(graphId, held = { reader: openReader(scope, graphId), version });
  return held.reader;
}

/** Drops what the readers keep. A correction changes cards, links and lists of a graph that keeps its identifier. */
export function forgetGraphs(scope: SessionScope): void {
  readers.delete(scope);
}

// ---- addresses ---------------------------------------------------------------------------------------

/** The key of the Files address that holds the Architecture address to return to. */
const RETURN_KEY = 'back';

/**
 * The address of a source location on the Files page of the repository, at the checkout that the graph was drawn from.
 * Line 0 opens the whole file. `back` is the Architecture address that the link was followed from, and the Files page
 * offers the way back to it.
 */
export function sourcePath(repositoryId: string, checkout: CheckoutRef | undefined, path: string, line = 0, back = ''): string {
  const address = filePath('/r/' + encodeURIComponent(repositoryId), refKey(checkout), path, line);
  return back ? `${address}&${new URLSearchParams({ [RETURN_KEY]: back })}` : address;
}

/**
 * The Architecture address that a Files address names as the way back, or nothing.
 * The address comes from the address bar, so only the address of an Architecture page inside this website is accepted.
 */
export function architectureReturn(query: URLSearchParams): string {
  const back = query.get(RETURN_KEY) ?? '';
  return /^\/[rp]\/[^/?#\s]+\/design\/architecture(\?[^#\s]*)?$/.test(back) ? back : '';
}

/** A Files address with the same way back to Architecture as the address that the person is on. */
export function keepReturn(address: string, query: URLSearchParams): string {
  const back = architectureReturn(query);
  return back ? `${address}${address.includes('?') ? '&' : '?'}${new URLSearchParams({ [RETURN_KEY]: back })}` : address;
}
