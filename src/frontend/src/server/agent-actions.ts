import type { MessageInitShape } from '@bufbuild/protobuf';
import type { CallOptions } from '@connectrpc/connect';
import type {
  CreateProjectRequestSchema, CreateProjectResponse, CreateRepositoryRequest, CreateRepositoryResponse,
} from '@lgtm/api/projects';
import type { LeadThreadView } from './agent-thread';
import type { SessionScope } from './sync';

const requestKeyHeader = 'Lgtm-Request-Key';

// The server can wait 25 seconds for the machine. Allow five more seconds for transport, as the folder helper does.
const repositoryAttemptTimeout = 30_000;
// CreateProject is one write on the server and holds no wait for the machine. A silent transport ends here,
// and the dialog keeps the key for a deliberate replay.
const projectAttemptTimeout = 30_000;

/** A conservative local window inside the server's retention of a request key. */
export const actionReplayWindow = 23 * 60 * 60 * 1000;

/** Returns a fresh request key for one protected intent. */
export function requestKey(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, '0')).join('');
}

/** Binds a call to its session lifetime and its request key. */
export function actionOptions(scope: SessionScope, key: string, signal: AbortSignal): CallOptions {
  return { signal: AbortSignal.any([scope.signal, signal]), headers: { [requestKeyHeader]: key } };
}

interface Retained { readonly key: string; readonly firstWall: number; readonly firstElapsed: number }

/** One frozen CreateRepository request and its key. */
export type RepositoryIntent = Retained & { readonly body: Readonly<Pick<CreateRepositoryRequest, 'clientId' | 'name'>> };
/** One frozen CreateProject request and its key. */
export type ProjectIntent = Retained & { readonly body: Readonly<MessageInitShape<typeof CreateProjectRequestSchema>> };

function retained(): Retained {
  return { key: requestKey(), firstWall: Date.now(), firstElapsed: performance.now() };
}

export function repositoryIntent(body: RepositoryIntent['body']): RepositoryIntent {
  return Object.freeze({ ...retained(), body: Object.freeze({ clientId: body.clientId, name: body.name }) });
}

export function projectIntent(body: ProjectIntent['body']): ProjectIntent {
  return Object.freeze({ ...retained(), body: Object.freeze({ ...body }) });
}

/** Whether a retained intent may still replay its key, by wall time and by elapsed time. */
export function withinReplayWindow(intent: Retained): boolean {
  return Math.max(Date.now() - intent.firstWall, performance.now() - intent.firstElapsed) < actionReplayWindow;
}

type ActionAttempt = { scope: SessionScope; signal: AbortSignal; isCurrent: () => boolean };

async function callAction<T>(
  key: string,
  { scope, signal, isCurrent }: ActionAttempt,
  call: (options: CallOptions) => Promise<T>,
  extra: Partial<CallOptions> = {},
): Promise<T | undefined> {
  if (!isCurrent()) return undefined;
  let reply: T;
  try {
    reply = await call({ ...actionOptions(scope, key, signal), ...extra });
  } catch (error) {
    if (!isCurrent()) return undefined;
    throw error;
  }
  return isCurrent() ? reply : undefined;
}

/** Sends the frozen repository request. An obsolete reply or failure returns undefined. */
export function createRepository(intent: RepositoryIntent, attempt: ActionAttempt): Promise<CreateRepositoryResponse | undefined> {
  return callAction(intent.key, attempt, (options) => attempt.scope.clients.projects.createRepository(intent.body, options),
    { timeoutMs: repositoryAttemptTimeout });
}

/** Sends the frozen project request. An obsolete reply or failure returns undefined. */
export function createProject(intent: ProjectIntent, attempt: ActionAttempt): Promise<CreateProjectResponse | undefined> {
  return callAction(intent.key, attempt, (options) => attempt.scope.clients.projects.createProject(intent.body, options),
    { timeoutMs: projectAttemptTimeout });
}

/** The state and actions of one mounted project lead, for both its head menu and its composer. */
export interface LeadActions {
  draft: string;
  setDraft(text: string): void;
  canSend: boolean;
  cancelTurn: bigint | undefined;
  canCancel: boolean;
  showStop: boolean;
  canStop: boolean;
  send(): void;
  cancel(turn: bigint): void;
  stop(): void;
  canReplay(kind: 'send' | 'cancel' | 'stop'): boolean;
  replay(kind: 'send' | 'cancel' | 'stop'): void;
}

// A stub of the test writer for item 6 of the plan `go-s5-web-agents`. The builder replaces its body.
export function bindRealLeadActions(
  scope: SessionScope, agentId: string, thread: () => LeadThreadView, isVisible: () => boolean,
): () => LeadActions {
  void scope; void agentId; void thread; void isVisible;
  return () => ({
    draft: '', setDraft() {}, canSend: false, cancelTurn: undefined, canCancel: false, showStop: false, canStop: false,
    send() {}, cancel() {}, stop() {}, canReplay: () => false, replay() {},
  });
}
