import { expectImport } from './import-navigation';
import type { MessageInitShape } from '@bufbuild/protobuf';
import type { CallOptions } from '@connectrpc/connect';
import { AgentFailureReason, AgentState, type MessageReferenceSchema, type PermissionLevel } from '@lgtm/api/agents';
import { ClientState } from '@lgtm/api/clients';
import type { RunMode } from '@lgtm/api/harness_settings';
import type {
  CreateProjectRequestSchema, CreateProjectResponse, CreateRepositoryRequest, CreateRepositoryResponse,
} from '@lgtm/api/projects';
import type { AnswerRequestRequestSchema, PermissionSettingsSchema } from '@lgtm/api/requests';
import { toast } from '../actions';
import { notify } from '../lib';
import { agentActionFailure, agentActionUnresolved, refusedAgentSignIn } from './agent-copy';
import { attachmentFailure } from './attachments';
import { agentChoiceMenus, currentLead, currentMachine, retainedAgent, type AgentChoiceMenus } from './agent-records';
import type { LeadThreadView } from './agent-thread';
import { questionSubmission, requestActionFailure, setQuestionSubmission, type RequestAnswer } from './requests';
import { expireSession, observeWatchUpdates, type SessionScope } from './sync';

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
  sending: boolean;
  resuming: boolean;
  draft: string;
  setDraft(text: string): void;
  canSend: boolean;
  /** The Send control can also replay the request represented by the current draft. */
  canSubmitDraft?: boolean;
  /** The Send now control can also replay an unresolved override of the current draft. */
  canSubmitSendNow: boolean;
  showSendNow: boolean;
  cancelTurn: bigint | undefined;
  canCancel: boolean;
  showStop: boolean;
  canStop: boolean;
  /** Resume shows on a stopped or failed lead. */
  showResume: boolean;
  canResume: boolean;
  /** Resume will check the managed checkout before opening the agent. */
  repairCheckout: boolean;
  /** True when a resume opens a new session with the original goal instead of the saved one. */
  resumeOpensNewSession: boolean;
  /** True when a resume continues the saved session from its last turn. */
  resumeContinuesSession: boolean;
  /**
   * True when a message with files may be sent: the same as `canSend`, but the text may be blank. Stage 2, part 8.
   */
  canSendFiles: boolean;
  /**
   * Sends the draft. With `attachmentIds`, the message names the uploaded files, and its text may be blank; with
   * `references`, it also names tasks and statements. True when the server accepted the message.
   */
  send(attachmentIds?: readonly string[], references?: readonly MessageReference[], sendNow?: boolean): Promise<boolean>;
  cancel(turn: bigint): void;
  stop(): void;
  /** Resumes a stopped or failed lead with the draft as its message, or with no message when the draft is blank. */
  resume(): void;
  canReplay(kind: LeadActionKind): boolean;
  replay(kind: LeadActionKind): void;
  /** True when "Compact conversation" may be sent: the agent is idle and its machine is online. Stage 2, part 8. */
  canCompact: boolean;
  /** Asks the harness of the idle agent to compact its conversation, as a turn. */
  compact(): void;
  /** The model and effort menus, undefined until the agents watch knows the agent. Stage 2, part 8. */
  choices: AgentChoiceMenus | undefined;
  /** True while a change of the model and effort is on its way to the server. */
  choicesBusy: boolean;
  /**
   * Changes the model and the effort, and with `signInId` the sign-in of part 6. A living agent takes them from its next
   * turn, a final one at its next start.
   */
  setChoices(modelId: string, effortId: string | undefined, signInId?: string): void;
  /** The sign-in of the agent, as the agents watch reports it. Stage 2, part 6. */
  signInId: string | undefined;
  /** The sign-in of a start that the harness refused as signed out, or undefined. Stage 2, part 6, rule 73. */
  refusedSignIn: string | undefined;
  /** True when the start failed because the harness is signed out, with or without a known sign-in. */
  signedOut: boolean;
}

/** A task or a statement that a message names. */
export type MessageReference = MessageInitShape<typeof MessageReferenceSchema>;

/** The protected actions of a lead, each with its own request key. */
export type LeadActionKind = 'send' | 'cancel' | 'stop' | 'resume' | 'compact';

type LeadRequest =
  | {
    readonly kind: 'send'; readonly generation: number;
    readonly body: {
      readonly agentId: string; readonly text: string;
      readonly attachmentIds?: readonly string[]; readonly references?: readonly MessageReference[];
      readonly sendNow?: boolean;
    };
  }
  | { readonly kind: 'cancel'; readonly body: { readonly agentId: string; readonly turn: bigint } }
  | { readonly kind: 'stop'; readonly body: { readonly agentId: string } }
  | {
    readonly kind: 'resume'; readonly body: { readonly agentId: string; readonly text?: string }; readonly generation: number;
    /** The thread revision of the final record that the resume was sent for. */
    readonly fromRevision: bigint;
  }
  | {
    readonly kind: 'compact'; readonly body: { readonly agentId: string };
    /** The thread revision of the idle record that the compaction was sent for. */
    readonly fromRevision: bigint;
  };
type LeadIntent = LeadRequest & Retained & { pending: boolean };

/**
 * Where a latch was set: the lead's thread revision, and the binding and snapshot attempt of the thread shown then.
 * The attempt is undefined while that thread has no snapshot yet.
 */
interface Latch { readonly revision: bigint; readonly binding: number; readonly attempt: object | undefined }

interface LeadActionState {
  draft: string;
  generation: number;
  send?: LeadIntent | undefined;
  /** The turn of an accepted send, until the watches show it. */
  acceptedTurn?: (Latch & { readonly turn: bigint }) | undefined;
  cancellations: Map<bigint, LeadIntent>;
  stop?: LeadIntent | undefined;
  /** An acknowledged stop, until the agents watch shows the lead stopping or final. */
  stopAcknowledged?: Latch | undefined;
  resume?: LeadIntent | undefined;
  /**
   * The thread revision of the final record whose resume the server accepted. The resume stores a note, so a record
   * with a newer revision, or one out of its final state, shows the resume, and the latch ends.
   */
  resumeAcknowledged?: bigint | undefined;
  compact?: LeadIntent | undefined;
  /**
   * The thread revision of the idle record whose compaction the server accepted. The compaction stores its note and
   * begins a turn, so a newer revision, or a record that is not idle, shows it, and the latch ends.
   */
  compactAcknowledged?: bigint | undefined;
  /** The thread of the newest binding of the lead. The release of the latches reads it. */
  thread?: (() => LeadThreadView) | undefined;
  /** Counts the bindings of the lead, so a latch knows whether the thread it was set on is still the one shown. */
  binding: number;
}

const leadActionsBySession = new WeakMap<SessionScope, Map<string, LeadActionState>>();
const leadAttemptTimeout = 30_000;

function leadActionState(scope: SessionScope, agentId: string): LeadActionState {
  let leads = leadActionsBySession.get(scope);
  if (!leads) {
    const sessionLeads = new Map<string, LeadActionState>();
    leads = sessionLeads;
    leadActionsBySession.set(scope, leads);
    scope.signal.addEventListener('abort', () => {
      for (const lead of sessionLeads.values()) {
        lead.draft = '';
        lead.send = undefined;
        lead.stop = undefined;
        lead.resume = undefined;
        lead.compact = undefined;
        lead.compactAcknowledged = undefined;
        lead.cancellations.clear();
      }
      sessionLeads.clear();
      leadActionsBySession.delete(scope);
    }, { once: true });
  }
  let state = leads.get(agentId);
  if (!state) {
    const created: LeadActionState = { draft: '', generation: 0, cancellations: new Map(), binding: 0 };
    leads.set(agentId, created);
    observeWatchUpdates(scope, () => releaseLatches(scope, agentId, created));
    state = created;
  }
  return state;
}

/**
 * Ends the latches of one lead. It runs when a watch delivers and when a reply sets a latch, never while a screen reads
 * the actions. A latch ends on the watched evidence of its action. It also ends when the lead's thread revision falls
 * below the revision at which it was set, or when a new snapshot of the thread replaces the one it was set on: after a
 * restore, the evidence may never come. A thread that another view opened later is not a replacement: its first
 * snapshot anchors the latch, as does the first snapshot of a thread that had none when the latch was set.
 */
function releaseLatches(scope: SessionScope, agentId: string, state: LeadActionState): void {
  const current = currentLead(scope, agentId);
  const retained = retainedAgent(scope, agentId);
  const view = state.thread?.();
  const record = current ? current.agent : retained ? retained.agent : view?.eligibleAgent;
  const final = record?.state === AgentState.STOPPED || record?.state === AgentState.FAILED;
  const anchored = <T extends Latch>(latch: T | undefined): T | undefined =>
    latch && view?.ready && (latch.binding !== state.binding || latch.attempt === undefined)
      ? { ...latch, binding: state.binding, attempt: view.attempt } : latch;
  state.stopAcknowledged = anchored(state.stopAcknowledged);
  state.acceptedTurn = anchored(state.acceptedTurn);
  const restored = (latch: Latch) => !!record && record.threadRevision < latch.revision ||
    !!view?.ready && view.attempt !== latch.attempt;
  if (state.stopAcknowledged && (record?.stopping || final || restored(state.stopAcknowledged))) {
    state.stopAcknowledged = undefined;
  }
  if (record && state.resumeAcknowledged !== undefined && (!final || record.threadRevision !== state.resumeAcknowledged)) {
    state.resumeAcknowledged = undefined;
  }
  if (record && state.compactAcknowledged !== undefined &&
      (record.state !== AgentState.IDLE || record.threadRevision > state.compactAcknowledged)) {
    state.compactAcknowledged = undefined;
  }
  // The accepted turn may already have finished by the time the unary reply arrives.
  const accepted = state.acceptedTurn;
  if (accepted && ((record?.activeTurn ?? 0n) >= accepted.turn ||
      !!view?.ready && view.items.some((item) => item.turn >= accepted.turn) || restored(accepted))) {
    state.acceptedTurn = undefined;
  }
}

function replayable(intent: LeadIntent | undefined): intent is LeadIntent {
  return !!intent && !intent.pending && withinReplayWindow(intent);
}

export function bindRealLeadActions(
  scope: SessionScope, agentId: string, thread: () => LeadThreadView, isVisible: () => boolean,
): () => LeadActions {
  const state = leadActionState(scope, agentId);
  state.thread = thread;
  state.binding++;
  const isCurrent = () => scope.isCurrent() && !scope.signal.aborted;
  const visible = () => isCurrent() && isVisible();
  // A reply can arrive after another view of the lead was opened. The latch then belongs to the thread shown now,
  // which is the one that releaseLatches reads.
  const latchHere = (): Latch => ({
    revision: (currentLead(scope, agentId)?.agent ?? retainedAgent(scope, agentId)?.agent)?.threadRevision ?? 0n,
    binding: state.binding,
    attempt: state.thread?.().attempt,
  });

  function readiness() {
    const view = thread();
    const shown = view.eligibleAgent;
    const current = currentLead(scope, agentId);
    const agent = current?.agent;
    // While the agents watch reconnects there is no current record. Stop agent then follows the last record that
    // the agents watch accepted, also one that arrived while the conversation was hidden, and a stop that cannot be
    // delivered errors through the usual path. A snapshot without the lead retains no agent. Send and cancel still
    // need the current record.
    const retained = retainedAgent(scope, agentId);
    const record = current ? agent : retained ? retained.agent : shown;
    const final = record?.state === AgentState.STOPPED || record?.state === AgentState.FAILED;
    const showStop = record?.state === AgentState.STARTING || record?.state === AgentState.WORKING || record?.state === AgentState.IDLE;
    const active = visible();
    const exactTurnReady = active && view.ready && !!agent && shown === agent &&
      currentMachine(scope, agent.clientId)?.state === ClientState.ONLINE;
    const cancelTurn = active && (shown?.activeTurn ?? 0n) > 0n ? shown?.activeTurn : undefined;
    const localStop = state.stop?.pending || replayable(state.stop) || state.stopAcknowledged;
    // From sprint 6 a message to a working lead joins its active turn, so Send stays open while the lead works.
    const sendReady = exactTurnReady &&
      (agent.state === AgentState.IDLE && agent.activeTurn === undefined || agent.state === AgentState.WORKING) &&
      !state.send?.pending && state.acceptedTurn === undefined && !agent.stopping && !localStop;
    // A message with files may have blank text (stage 2, part 8).
    const canSend = sendReady && !!state.draft.trim();
    const canCancel = cancelTurn !== undefined && (exactTurnReady && !state.cancellations.get(cancelTurn)?.pending ||
      replayable(state.cancellations.get(cancelTurn)));
    const canStop = active && !!record && showStop && !record.stopping && !state.stop?.pending && !state.stopAcknowledged;
    // Resume needs the current record, because only it says whether the server would accept a resume now.
    const resumeReady = active && !!agent && (agent.state === AgentState.STOPPED || agent.state === AgentState.FAILED) &&
      currentMachine(scope, agent.clientId)?.state === ClientState.ONLINE;
    const canResume = resumeReady && agent.canResume && !state.resume?.pending && state.resumeAcknowledged === undefined;
    // A compaction by hand is a turn of an idle agent, so it waits for any message or compaction already on its way.
    const canCompact = exactTurnReady && agent.state === AgentState.IDLE && agent.activeTurn === undefined &&
      !agent.stopping && !localStop && !state.send?.pending && state.acceptedTurn === undefined &&
      !state.compact?.pending && state.compactAcknowledged === undefined;
    return {
      canSend, canSendFiles: sendReady, canCompact, showSendNow: cancelTurn !== undefined || (active && !!shown?.hasUsageHeldMessages),
      cancelTurn, canCancel, showStop: active && showStop, canStop,
      showResume: active && final, canResume, resumeOpensNewSession: active && final && !!record?.resumeOpensNewSession,
      // A lead that failed before its start has no saved session to continue.
      resumeContinuesSession: active && final && !record?.resumeOpensNewSession && !record?.failure?.beforeStart,
    };
  }

  function draftReplay(kind: 'send' | 'resume'): LeadIntent | undefined {
    const intent = state[kind];
    if (replayable(intent) && intent.kind === kind && intent.generation === state.generation) return intent;
  }
  const sendReplay = () => draftReplay('send');

  /**
   * The unresolved resume of the current draft, while the current record is still the final record it was sent for.
   * A newer revision means the lead started and ended again, so the old key would return the earlier start's receipt:
   * the old intent is then dropped, and Resume sends a new request for the record on screen.
   */
  function resumeReplay(): LeadIntent | undefined {
    const intent = draftReplay('resume');
    if (intent?.kind !== 'resume') return;
    const record = currentLead(scope, agentId)?.agent;
    if (!record) return;
    if (record.threadRevision === intent.fromRevision) return intent;
    state.resume = undefined;
  }

  function intentForReplay(kind: LeadRequest['kind']): LeadIntent | undefined {
    if (!visible()) return;
    if (kind === 'resume') return readiness().canResume ? resumeReplay() : undefined;
    if (kind !== 'cancel') {
      const intent = state[kind];
      return replayable(intent) ? intent : undefined;
    }
    let latest: LeadIntent | undefined;
    for (const [turn, intent] of state.cancellations) {
      if (intent.pending) continue;
      if (withinReplayWindow(intent)) latest = intent;
      else state.cancellations.delete(turn);
    }
    return latest;
  }

  /** Sends an intent. True when the server accepted it. */
  async function dispatch(intent: LeadIntent): Promise<boolean> {
    intent.pending = true;
    notify();
    const attempt = { scope, signal: scope.signal, isCurrent };
    const options = { timeoutMs: leadAttemptTimeout };
    const agents = scope.clients.agents;
    const forget = () => {
      if (intent.kind === 'cancel') state.cancellations.delete(intent.body.turn);
      else state[intent.kind] = undefined;
    };
    const currentFeedback = () => visible() &&
      (intent.kind !== 'send' && intent.kind !== 'resume' || state.generation === intent.generation);

    let accepted = false;
    try {
      if (intent.kind === 'send') {
        const { attachmentIds, references, ...body } = intent.body;
        const request = { ...body, ...(attachmentIds && { attachmentIds: [...attachmentIds] }), ...(references && { references: [...references] }) };
        const reply = await callAction(intent.key, attempt, (options) => agents.sendMessage(request, options), options);
        if (!reply || !isCurrent()) return false;
        accepted = true;
        state.acceptedTurn = { turn: reply.turn, ...latchHere() };
        releaseLatches(scope, agentId, state);
        if (currentFeedback()) state.draft = '';
      } else if (intent.kind === 'cancel') {
        await callAction(intent.key, attempt, (options) => agents.cancelReply(intent.body, options), options);
      } else if (intent.kind === 'compact') {
        await callAction(intent.key, attempt, (options) => agents.compactAgent(intent.body, options), options);
        if (!isCurrent()) return false;
        const now = currentLead(scope, agentId)?.agent;
        if (!now || now.state === AgentState.IDLE && now.threadRevision <= intent.fromRevision) {
          state.compactAcknowledged = intent.fromRevision;
        }
        releaseLatches(scope, agentId, state);
      } else if (intent.kind === 'resume') {
        const reply = await callAction(intent.key, attempt, (options) => agents.resumeAgent(intent.body, options), options);
        if (!reply || !isCurrent()) return false;
        const now = currentLead(scope, agentId)?.agent;
        // The watch may already show the resumed lead. Only a lead still shown as final at its old revision is latched.
        if (!now || (now.state === AgentState.STOPPED || now.state === AgentState.FAILED) && now.threadRevision <= intent.fromRevision) {
          state.resumeAcknowledged = intent.fromRevision;
        }
        if (currentFeedback()) state.draft = '';
      } else {
        await callAction(intent.key, attempt, (options) => agents.stopAgent(intent.body, options), options);
        if (isCurrent()) {
          state.stopAcknowledged = latchHere();
          releaseLatches(scope, agentId, state);
        }
      }
      if (isCurrent()) forget();
    } catch (error) {
      if (!isCurrent() || expireSession(scope, error)) return false;
      if (!agentActionUnresolved(error)) forget();
      // A refusal of a message with files can name an attachment (stage 2, part 8).
      if (currentFeedback()) toast(intent.kind === 'send' ? attachmentFailure(error) : agentActionFailure(error), 'error');
    } finally {
      if (isCurrent()) {
        intent.pending = false;
        notify();
      }
    }
    return accepted;
  }

  function start(request: LeadRequest): Promise<boolean> {
    Object.freeze(request.body);
    const intent: LeadIntent = { ...request, ...retained(), pending: false };
    if (intent.kind === 'cancel') state.cancellations.set(intent.body.turn, intent);
    else state[intent.kind] = intent;
    return dispatch(intent);
  }

  function send(attachmentIds: readonly string[] = [], references: readonly MessageReference[] = [], sendNow = false): Promise<boolean> {
    if (!visible()) return Promise.resolve(false);
    const body = {
      agentId, text: state.draft,
      ...(attachmentIds.length ? { attachmentIds: [...attachmentIds] } : {}),
      ...(references.length ? { references: [...references] } : {}),
      ...(sendNow ? { sendNow: true } : {}),
    };
    // A send whose outcome is open is sent again under its key while the draft and its files are the same.
    const retry = sendReplay();
    if (retry && fingerprint(retry.body) === fingerprint(body)) return dispatch(retry);
    const ready = readiness();
    if (!(attachmentIds.length ? ready.canSendFiles : ready.canSend)) return Promise.resolve(false);
    return start({ kind: 'send', body, generation: state.generation });
  }

  function cancel(turn: bigint): void {
    const ready = readiness();
    if (!ready.canCancel || ready.cancelTurn !== turn) return;
    const retry = state.cancellations.get(turn);
    if (replayable(retry)) void dispatch(retry);
    else start({ kind: 'cancel', body: { agentId, turn } });
  }

  function stop(): void {
    if (!readiness().canStop) return;
    if (replayable(state.stop)) void dispatch(state.stop);
    else start({ kind: 'stop', body: { agentId } });
  }

  function resume(): void {
    // A retry passes the same checks as a first attempt: the current record, an online machine and the server's word.
    const record = currentLead(scope, agentId)?.agent;
    if (!readiness().canResume || !record) return;
    const retry = resumeReplay();
    if (retry) {
      void dispatch(retry);
      return;
    }
    // A blank box means no message: the server then stores its carry-on message.
    const text = state.draft.trim() ? state.draft : undefined;
    start({
      kind: 'resume', body: { agentId, ...(text !== undefined && { text }) }, generation: state.generation,
      fromRevision: record.threadRevision,
    });
  }

  function compact(): void {
    const record = currentLead(scope, agentId)?.agent;
    if (!readiness().canCompact || !record) return;
    // A compaction whose outcome is open is sent again under its key while the record is the one it was sent for.
    const retry = state.compact;
    if (replayable(retry) && retry.kind === 'compact' && retry.fromRevision === record.threadRevision) {
      void dispatch(retry);
      return;
    }
    start({ kind: 'compact', body: { agentId }, fromRevision: record.threadRevision });
  }

  function setChoices(modelId: string, effortId: string | undefined, signInId?: string): void {
    if (!visible()) return;
    void setAgentChoicesOnServer(scope, agentId, {
      modelId, ...(effortId !== undefined && { effortId }), ...(signInId !== undefined && { signInId }),
    });
  }

  return () => {
    const ready = readiness();
    const shown = visible();
    const record = shown ? retainedAgent(scope, agentId)?.agent : undefined;
    const retry = shown ? sendReplay() : undefined;
    return {
      ...ready,
      sending: !!state.send?.pending || state.acceptedTurn !== undefined,
      resuming: !!state.resume?.pending || state.resumeAcknowledged !== undefined,
      signInId: record?.signInId,
      refusedSignIn: refusedAgentSignIn(record),
      repairCheckout: record?.state === AgentState.FAILED && record.failure?.reason === AgentFailureReason.FOLDER_CHANGED &&
        !!record.branch && !!record.worktreePath,
      signedOut: record?.state === AgentState.FAILED && record.failure?.reason === AgentFailureReason.SIGNED_OUT,
      choices: shown ? agentChoiceMenus(scope, agentId) : undefined,
      choicesBusy: agentChoicesPending(scope, agentId),
      compact, setChoices,
      draft: visible() ? state.draft : '',
      canSubmitDraft: ready.canSend || (retry?.kind === 'send' && !retry.body.sendNow),
      canSubmitSendNow: ready.canSend || (retry?.kind === 'send' && !!retry.body.sendNow),
      setDraft(text) {
        if (!visible()) return;
        state.draft = text;
        state.generation++;
        notify();
      },
      send, cancel, stop, resume,
      canReplay: (kind) => !!intentForReplay(kind),
      replay(kind) {
        const retry = intentForReplay(kind);
        if (retry) void dispatch(retry);
      },
    };
  };
}

// ---- requests, levels and permission settings (stage 1, part 2) ------------------------------
// Each target has at most one call at a time. A call whose outcome is open keeps its key, and a second call
// with the same body for the same target replays it. A call with another body gets a new key.

type ServerIntent = Retained & { readonly fingerprint: string; pending: boolean };
const serverIntentsBySession = new WeakMap<SessionScope, Map<string, ServerIntent>>();
const serverAttemptTimeout = 30_000;

function serverIntents(scope: SessionScope): Map<string, ServerIntent> {
  let intents = serverIntentsBySession.get(scope);
  if (!intents) {
    const sessionIntents = new Map<string, ServerIntent>();
    intents = sessionIntents;
    serverIntentsBySession.set(scope, intents);
    scope.signal.addEventListener('abort', () => {
      sessionIntents.clear();
      serverIntentsBySession.delete(scope);
    }, { once: true });
  }
  return intents;
}

const fingerprint = (body: unknown) => JSON.stringify(body, (_key, value: unknown) => typeof value === 'bigint' ? String(value) : value);

async function retainedServerCall<T>(
  scope: SessionScope, target: string, body: unknown, call: (options: CallOptions) => Promise<T>,
  onResult?: (error?: string, result?: T) => void,
): Promise<T | undefined> {
  const isCurrent = () => scope.isCurrent() && !scope.signal.aborted;
  if (!isCurrent()) return undefined;
  const intents = serverIntents(scope);
  const previous = intents.get(target);
  if (previous?.pending) return undefined;
  const print = fingerprint(body);
  const intent: ServerIntent = previous && previous.fingerprint === print && withinReplayWindow(previous)
    ? previous : { ...retained(), fingerprint: print, pending: false };
  intents.set(target, intent);
  intent.pending = true;
  notify();
  try {
    const reply = await callAction(intent.key, { scope, signal: scope.signal, isCurrent }, call, { timeoutMs: serverAttemptTimeout });
    if (reply !== undefined && intents.get(target) === intent) {
      intents.delete(target);
      onResult?.(undefined, reply);
    }
    return reply;
  } catch (error) {
    if (!isCurrent() || expireSession(scope, error)) return undefined;
    if (!agentActionUnresolved(error) && intents.get(target) === intent) intents.delete(target);
    const message = requestActionFailure(error);
    onResult?.(message);
    toast(message, 'error');
    return undefined;
  } finally {
    intent.pending = false;
    if (isCurrent()) notify();
  }
}

const answerTarget = (requestId: string) => 'answer:' + requestId;
const levelTarget = (agentId: string) => 'level:' + agentId;
const choicesTarget = (agentId: string) => 'choices:' + agentId;
const settingsTarget = 'permission-settings';
const runModeTarget = (agentId: string) => 'run-mode:' + agentId;

export function changeAgentRunModeOnServer(scope: SessionScope, agentId: string, runMode: RunMode) {
  const body = { agentId, runMode };
  return retainedServerCall(scope, runModeTarget(agentId), body, (options) => scope.clients.agents.changeAgentRunMode(body, options));
}

export function agentRunModePending(scope: SessionScope, agentId: string): boolean {
  return !!serverIntentsBySession.get(scope)?.get(runModeTarget(agentId))?.pending;
}

/** Answers one open request. True when the server stored the answer. */
export async function answerRequestOnServer(scope: SessionScope, requestId: string, answer: RequestAnswer): Promise<boolean> {
  if (questionSubmission(scope, requestId)?.submitted) return false;
  const body: MessageInitShape<typeof AnswerRequestRequestSchema> = { requestId, ...answer };
  const from = globalThis.location?.hash;
  const selected = answer.answer?.case === 'answers' && answer.answer.value.answers?.[0]?.options?.[0] === 0;
  const reply = await retainedServerCall(scope, answerTarget(requestId), body,
    (options) => scope.clients.requests.answerRequest(body, options),
    (error, result) => {
      // Only a server-confirmed import project bound to this request can cause navigation.
      if (!error && selected && from) expectImport(scope, requestId, from);
      const saved = result?.request?.id === requestId ? result.request.answer?.answer : undefined;
      setQuestionSubmission(scope, requestId, error === undefined
        ? { submitted: true, answers: saved?.case === 'answers' ? saved.value.answers : undefined }
        : { submitted: false, error });
    });
  return reply !== undefined;
}

/** True while an answer to the request is on its way to the server. */
export function requestAnswerPending(scope: SessionScope, requestId: string): boolean {
  return !!serverIntentsBySession.get(scope)?.get(answerTarget(requestId))?.pending;
}

/** Sets the permission level of an agent. True when the server stored the level. */
export async function setAgentLevelOnServer(scope: SessionScope, agentId: string, level: PermissionLevel): Promise<boolean> {
  const body = { agentId, level };
  const reply = await retainedServerCall(scope, levelTarget(agentId), body,
    (options) => scope.clients.agents.setAgentLevel(body, options));
  return reply !== undefined;
}

/** True while a change of the agent's level is on its way to the server. */
export function agentLevelPending(scope: SessionScope, agentId: string): boolean {
  return !!serverIntentsBySession.get(scope)?.get(levelTarget(agentId))?.pending;
}

/** Replaces the owner's permission settings. True when the server stored them. */
export async function setPermissionSettingsOnServer(
  scope: SessionScope, settings: MessageInitShape<typeof PermissionSettingsSchema>,
): Promise<boolean> {
  const body = { settings };
  const reply = await retainedServerCall(scope, settingsTarget, body,
    (options) => scope.clients.requests.setPermissionSettings(body, options));
  return reply !== undefined;
}

/** True while a change of the permission settings is on its way to the server. */
export function permissionSettingsPending(scope: SessionScope): boolean {
  return !!serverIntentsBySession.get(scope)?.get(settingsTarget)?.pending;
}

/**
 * Changes the model and the effort of an agent. The server checks them against the latest description of the
 * agent's harness on its machine. With `signInId` it also changes the agent's sign-in of part 6. True when the
 * server stored them. Stage 2, part 8.
 */
export async function setAgentChoicesOnServer(
  scope: SessionScope, agentId: string, choice: { modelId: string; effortId?: string; signInId?: string },
): Promise<boolean> {
  const body = {
    agentId, modelId: choice.modelId, ...(choice.effortId !== undefined && { effortId: choice.effortId }),
    ...(choice.signInId !== undefined && { signInId: choice.signInId }),
  };
  const reply = await retainedServerCall(scope, choicesTarget(agentId), body,
    (options) => scope.clients.agents.setAgentChoices(body, options));
  return reply !== undefined;
}

/** True while a change of the agent's model and effort is on its way to the server. */
export function agentChoicesPending(scope: SessionScope, agentId: string): boolean {
  return !!serverIntentsBySession.get(scope)?.get(choicesTarget(agentId))?.pending;
}
