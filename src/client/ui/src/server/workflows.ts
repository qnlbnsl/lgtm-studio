// Agent profiles and workflows on the server.
//
// Studio ships profiles and workflows. The owner's global versions and a repository's own files come before them, by
// the same identifier. Each save is a version: a save names the version it began from and the files that its page showed,
// and gets `aborted` when one of them changed.
// The run of a project shows its steps, its limits and the starts that wait.
import { clone, create, equals, toJson } from '@bufbuild/protobuf';
import { randomId } from '../secure-context';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import {
  AgentFolder, AgentWork, MoveActor, PhaseScope, ReviewVendorRule, SprintLane, WorkflowAgentSchema, WorkflowBlockSchema, WorkflowMoveSchema, WorkflowPhaseSchema,
  WorkflowRequirementSchema, WorkflowSchema, WorkflowSettingsSchema, WorkflowStepSchema,
  type Workflow, type WorkflowAgent, type WorkflowBlock, type WorkflowMove, type WorkflowPhase, type WorkflowRequirement, type WorkflowStep,
} from '@lgtm/api/work';
import { ModelWorkArea } from '@lgtm/api/model_defaults';
import {
  AgentProfileSchema, DefinitionCauseSchema, DefinitionDecision, DefinitionKind, DefinitionScope, DefinitionState, SuggestedChangeState, WorkflowLimitKind, WorkflowRunState, WorkflowService, WorkflowStepState,
  type AgentAction, type AgentProfile, type CheckDefinitionResponse, type DefinitionCause, type DefinitionEntry, type DefinitionFile, type DefinitionOrigin, type DefinitionVersion, type DefinitionVersionRef,
  type GetDefinitionResponse, type ListDefinitionsResponse, type SuggestedChange,
  type ReadRepositoryDefinitionsResponse, type WorkflowDiagnostic, type WorkflowRun, type WorkflowRunList,
} from '@lgtm/api/workflows';
import { t } from '../texts';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { captureSession, expireSession, reason, type SessionScope } from './sync';
import { feeds, mapFrames } from './tests';

export {
  AgentFolder, AgentWork, DefinitionDecision, DefinitionKind, DefinitionScope, DefinitionState, ModelWorkArea, MoveActor, PhaseScope, ReviewVendorRule, SprintLane,
  SuggestedChangeState, WorkflowLimitKind, WorkflowRunState, WorkflowStepState,
};
export type {
  AgentAction, AgentProfile, DefinitionCause, DefinitionEntry, DefinitionFile, DefinitionVersion, SuggestedChange, Workflow, WorkflowAgent, WorkflowBlock, WorkflowDiagnostic, WorkflowMove, WorkflowPhase,
  WorkflowRequirement, WorkflowRun, WorkflowStep,
};

/** True when the server answers profiles and workflows. */
export const workflowsOffered = (): boolean => offers(WorkflowService.typeName);

/** The sentence of a failed call. */
export const failure = (error: unknown): string => reason(error);

// A changing call keeps its request key while its outcome is unknown, so a second click sends the same request.
const keys = new Map<string, string>();
let keysOf: SessionScope | null = null;

const unanswered = (error: unknown) => !(error instanceof ConnectError) || error.code === Code.DeadlineExceeded || error.code === Code.Unavailable
  || (error.code === Code.Unknown && error.cause instanceof TypeError);

function session(): SessionScope {
  const scope = captureSession();
  if (!scope) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Unauthenticated);
  if (keysOf !== scope) { keys.clear(); keysOf = scope; }
  return scope;
}

async function change<T>(intent: string, call: (scope: SessionScope, options: CallOptions) => Promise<T>): Promise<T> {
  const scope = session();
  const key = keys.get(intent) ?? requestKey();
  keys.set(intent, key);
  try {
    const reply = await call(scope, actionOptions(scope, key, scope.signal));
    keys.delete(intent);
    return reply;
  } catch (error) {
    expireSession(scope, error);
    if (!unanswered(error)) keys.delete(intent);
    throw error;
  }
}

async function read<T>(call: (scope: SessionScope, options: CallOptions) => Promise<T>): Promise<T> {
  const scope = session();
  try {
    return await call(scope, { signal: scope.signal });
  } catch (error) {
    expireSession(scope, error);
    throw error;
  }
}

/** The name of a definition: its kind, where it is kept, and its identifier. */
export interface Ref { kind: DefinitionKind; scope: DefinitionScope; repositoryId: string; id: string }
export const refOf = (e: { ref?: { kind: DefinitionKind; scope: DefinitionScope; repositoryId: string; id: string } | undefined }): Ref =>
  ({ kind: e.ref!.kind, scope: e.ref!.scope, repositoryId: e.ref!.repositoryId, id: e.ref!.id });
const refKey = (r: Ref) => [r.kind, r.scope, r.repositoryId, r.id].join('/');

/** The version that a save begins from, with the checksum of its content. It can be of a wider scope than the save. */
export interface Base { ref: Ref; version: number; sha256: Uint8Array }
/** The files that a write changes in a repository's main checkout, the checksum that binds the write to them, and why the checkout refuses it now. */
export interface Writes { files: DefinitionFile[]; filesSha256: Uint8Array; filesProblem: string }
/** A definition at one version, with its other versions, where the version comes from, the base of the next save, and the files that a proposal changes.
 *  `active` is what a proposal replaces: the repository's active version, or the global or shipped one in its place. */
export interface Opened<T> extends Writes { value: T; version: number; base: Base | undefined; versions: DefinitionVersion[]; origin?: DefinitionOrigin | undefined; active?: Definition | undefined }
/** The profile that the next change starts from. */
export interface Draft { profile: AgentProfile; base: Base }
export type Definition = { case: 'profile'; value: AgentProfile } | { case: 'workflow'; value: Workflow };

/** The workflows that a project of a repository can take: the repository's own before the global and the shipped one with the same identifier. */
export const workflowsFor = (entries: DefinitionEntry[], repositoryId: string): DefinitionEntry[] =>
  [...new Map(entries.filter((e) => e.ref!.kind === DefinitionKind.WORKFLOW && (e.current || e.ref!.scope === DefinitionScope.SHIPPED) && e.ref!.id !== 'repository-import' && (!e.ref!.repositoryId || e.ref!.repositoryId === repositoryId))
    .sort((a, b) => a.ref!.scope - b.ref!.scope).map((e) => [e.ref!.id, e])).values()];

/** Every profile and workflow, and the workflow that each repository chose. */
export const listDefinitions = (): Promise<ListDefinitionsResponse> =>
  read((scope, options) => scope.clients.workflows.listDefinitions({}, options));

const baseIn = (reply: GetDefinitionResponse): Base | undefined => reply.base && { ref: refOf(reply.base), version: reply.base.version, sha256: reply.baseSha256 };

/** A definition at a version, or at the one that new runs use. */
export async function readDefinition(ref: Ref, version?: number): Promise<Opened<Definition>> {
  const reply = await read((scope, options) => scope.clients.workflows.getDefinition({ ref, ...(version !== undefined ? { version } : {}) }, options));
  if (!reply.definition.case) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Internal);
  return { value: reply.definition, version: reply.version?.version ?? 0, base: baseIn(reply), versions: reply.versions, origin: reply.origin,
    files: reply.files, filesSha256: reply.filesSha256, filesProblem: reply.filesProblem,
    active: reply.active.case === 'activeProfile' ? { case: 'profile', value: reply.active.value } : reply.active.case === 'activeWorkflow' ? { case: 'workflow', value: reply.active.value } : undefined };
}

/** A definition as its editor opens it: at a version, or at the proposed one before the active one, because the next save replaces that proposal. */
export async function openDefinition(ref: Ref, version?: number): Promise<Opened<Definition>> {
  const read = await readDefinition(ref, version);
  const proposed = version === undefined && read.versions.find((v) => v.state === DefinitionState.PROPOSED);
  return proposed && proposed.version !== read.version ? readDefinition(ref, proposed.version) : read;
}

/** The profile that a suggestion, a withdrawal or a return to an earlier version changes. */
export async function readDraft(ref: Ref): Promise<Draft> {
  const reply = await read((scope, options) => scope.clients.workflows.getDefinition({ ref, draft: true }, options));
  const base = baseIn(reply);
  if (reply.definition.case !== 'profile' || !base) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Internal);
  return { profile: reply.definition.value, base };
}

/** The profile that a run keeps for one of its agents, with the prompt that its agents get. */
export async function readRunProfile(runId: string, agent: string): Promise<Pick<Opened<Definition>, 'value' | 'version' | 'versions'>> {
  const reply = await read((scope, options) => scope.clients.workflows.getRunProfile({ runId, agent }, options));
  if (!reply.profile) throw new ConnectError(t('server.sync.reason.the_server_did_not_answer'), Code.Internal);
  return { value: { case: 'profile', value: reply.profile }, version: reply.version, versions: [] };
}

/** The rules that a draft breaks, the actions that a step's profile lacks, and the files that a save writes. */
export const checkDefinition = (ref: Ref, definition: Definition): Promise<CheckDefinitionResponse> =>
  read((scope, options) => scope.clients.workflows.checkDefinition({ ref, definition }, options));

const baseKey = (b: Base | undefined): string => b ? `${refKey(b.ref)}@${b.version}:${b.sha256.join('.')}` : '';

/** Saves the next version, which is only proposed in a repository, and there writes the files that `writes` showed. Without a base, nothing has the identifier.
 *  A change with a cause writes no file. */
export async function saveDefinition(ref: Ref, base: Base | undefined, definition: Definition, writes?: Writes, cause?: DefinitionCause['cause']): Promise<number> {
  const why = cause ? JSON.stringify(toJson(DefinitionCauseSchema, create(DefinitionCauseSchema, { cause }))) : '';
  const filesSha256 = writes?.filesSha256 ?? new Uint8Array();
  const intent = `save:${refKey(ref)}:${baseKey(base)}:${filesSha256.join('.')}:${why}:${fingerprint(definition.value)}`;
  return (await change(intent, (scope, options) => scope.clients.workflows.saveDefinition(
    { ref, definition, filesSha256, ...(base && { base: { ref: base.ref, version: base.version }, baseSha256: base.sha256 }), ...(cause && { cause: { cause } }) }, options))).version;
}

/** Writes the files that the page of a proposed version showed into the repository's main checkout. */
export async function writeDefinitionFiles(ref: Ref, version: number, { filesSha256 }: Writes): Promise<void> {
  await change(`write:${refKey(ref)}:${version}:${filesSha256.join('.')}`, (scope, options) => scope.clients.workflows.writeDefinitionFiles({ ref, version, filesSha256 }, options));
}

/** Every suggestion that a version of a profile carried or proposes, with the runs that received it. */
export const listSuggestedChanges = (repositoryId: string): Promise<SuggestedChange[]> =>
  read((scope, options) => scope.clients.workflows.listSuggestedChanges({ repositoryId }, options)).then((r) => r.changes);

/** One change of the list, with its receivers from the offset. */
export const readSuggestedChange = (one: SuggestedChange, receiverOffset: number): Promise<SuggestedChange | undefined> =>
  read((scope, options) => scope.clients.workflows.listSuggestedChanges({ ref: one.ref, change: one.change, receiverOffset }, options)).then((r) => r.changes[0]);

/** What a decision is about. An approval and a rejection name what the page showed of the version. */
export type Decided = Pick<DefinitionVersion, 'version' | 'runningAgents'> & Partial<Pick<DefinitionVersion, 'replaces'>>;

/** The owner's decision of a version. Retiring version 0 retires every version of a definition. */
export async function decideDefinition(ref: Ref, of: Decided, decision: DefinitionDecision): Promise<void> {
  const replaces = decision === DefinitionDecision.APPROVE || decision === DefinitionDecision.REJECT ? of.replaces ?? [] : [];
  const named = (v: DefinitionVersionRef | undefined) => v ? refKey(refOf(v)) + '@' + v.version : '';
  const shown = replaces.map((r) => [named(r.version), named(r.active), r.activeSha256.join('.'), r.sourceCommit, r.filesSha256.join('.'), ...r.uses.map(named)].join('>')).join();
  await change(`decide:${refKey(ref)}:${of.version}:${decision}:${shown}`, (scope, options) => scope.clients.workflows.decideDefinition({ ref, version: of.version, decision, replaces }, options));
}

/** Reads the profiles and workflows at the commit of a repository's main checkout. */
export const readRepositoryDefinitions = (repositoryId: string): Promise<ReadRepositoryDefinitionsResponse> =>
  change('read:' + repositoryId, (scope, options) => scope.clients.workflows.readRepositoryDefinitions({ repositoryId }, options));

/** The Studio tools and permissions that a profile can have. */
export const listAgentActions = (): Promise<AgentAction[]> =>
  read((scope, options) => scope.clients.workflows.listAgentActions({}, options)).then((r) => r.actions);

/** The workflow of the new projects of a repository, or of the next run of a project. */
export async function chooseWorkflow(subject: { repositoryId: string } | { projectId: string }, workflowId: string): Promise<void> {
  const of = 'projectId' in subject ? { case: 'projectId' as const, value: subject.projectId } : { case: 'repositoryId' as const, value: subject.repositoryId };
  await change(`choose:${of.case}:${of.value}:${workflowId}`, (scope, options) => scope.clients.workflows.chooseWorkflow({ subject: of, workflowId }, options));
}

// A project has one row: its newest run.
const runFeeds = feeds<WorkflowRun>((scope, projectId, signal) =>
  mapFrames<WorkflowRunList, WorkflowRun>(scope.clients.workflows.watchWorkflowRun({ projectId }, { signal }), (all) => all.runs), (run) => run.projectId, undefined, workflowsOffered);
/** The newest run of a project, while the calling component is mounted. */
export function useRun(scope: SessionScope | null, projectId: string): { run: WorkflowRun | undefined; ready: boolean } {
  const { rows, ready } = runFeeds.use(scope, projectId);
  return { run: rows[0], ready };
}

/** The owner's decision of a step. */
export async function decideStep(runId: string, stepId: string, attempt: number, approved: boolean, why: string): Promise<void> {
  await change(`step:${runId}:${stepId}:${attempt}:${approved}:${why}`, (scope, options) => scope.clients.workflows.decideStep({ runId, stepId, attempt, approved, reason: why }, options));
}
/** Starts a step again after its last attempt. */
export async function retryStep(runId: string, stepId: string, attempt: number): Promise<void> {
  await change(`retry:${runId}:${stepId}:${attempt}`, (scope, options) => scope.clients.workflows.retryStep({ runId, stepId, attempt }, options));
}
/** Takes a start out of the queue. */
export async function cancelQueuedStart(id: string): Promise<void> {
  await change('cancel:' + id, (scope, options) => scope.clients.workflows.cancelQueuedStart({ id }, options));
}

// ---- the draft of the editor -------------------------------------------------------------------
/** A copy of a workflow that the editor may change. */
export const copyWorkflow = (w: Workflow): Workflow => clone(WorkflowSchema, w);
/** True when two workflows hold the same content. */
export const sameWorkflow = (a: Workflow, b: Workflow): boolean => equals(WorkflowSchema, a, b);
// A short mark of a draft's content, so that a save of the same draft keeps its request key.
function fingerprint(w: Workflow | AgentProfile): string {
  const text = JSON.stringify(w, (_k, v: unknown) => typeof v === 'bigint' ? String(v) : v);
  let h = 0;
  for (let i = 0; i < text.length; i++) h = (Math.imul(h, 31) + text.charCodeAt(i)) | 0;
  return (h >>> 0).toString(36) + ':' + text.length;
}

/** The gate words of the server's fixed list. */
export const GATES = ['end_result_agreed', 'tasks_done', 'review_closed', 'fix_users_cannot_see'] as const;

/** The place whose agent does a phase's own steps and moves work out of it. */
export const leadOf = (w: Workflow, phase: WorkflowPhase): string => phase.agent || w.agents[0]?.id || '';
/** The place that a new block starts with: the first one that builds. */
const builderOf = (w: Workflow): string => (w.agents.find((a) => a.work === AgentWork.BUILD) ?? w.agents[0])?.id ?? '';

/** A new identifier of the form of a phase's: a lower-case letter, then letters, digits, dashes or underscores. */
export function newId(prefix: 'phase' | 'block' | 'step' | 'agent', taken: Set<string>): string {
  for (;;) {
    const id = `${prefix}-${randomId().replace(/-/g, '').slice(0, 8)}`;
    if (!taken.has(id)) return id;
  }
}

/** Every identifier of the phases and blocks of a workflow. */
export const identifiers = (w: Workflow): Set<string> => new Set([...w.phases.flatMap((p) => [p.id, ...p.blocks.map((b) => b.id)]), ...w.steps.map((x) => x.id)]);

/** A new phase after `after`, in its scope and lane, with one block. */
export function newPhase(w: Workflow, after: WorkflowPhase | undefined, name: string, blockName: string): WorkflowPhase {
  const taken = identifiers(w);
  const id = newId('phase', taken); taken.add(id);
  return create(WorkflowPhaseSchema, {
    id, name, scope: after?.scope ?? PhaseScope.SPRINT, lane: after?.lane ?? SprintLane.PLANNED, steps: '', first: false, agent: after?.agent ?? w.agents[0]?.id ?? '',
    blocks: [create(WorkflowBlockSchema, { id: newId('block', taken), name: blockName, agent: builderOf(w), steps: '' })],
  });
}

/** A new block. */
export const newBlock = (w: Workflow, name: string): WorkflowBlock => create(WorkflowBlockSchema, { id: newId('block', identifiers(w)), name, agent: builderOf(w), steps: '' });

/** A new move. A side names a phase, and a block of it or the phase as a whole. */
export const newMove = (from: { phase: string; block: string }, to: { phase: string; block: string }, label: string, by: MoveActor, gate: string): WorkflowMove =>
  create(WorkflowMoveSchema, { fromPhaseId: from.phase, fromBlockId: from.block, toPhaseId: to.phase, toBlockId: to.block, label, by, gate });

/** The settings of a workflow, with the shipped values' shape when the workflow has none. */
export const settingsOf = (w: Workflow) => w.settings ?? create(WorkflowSettingsSchema, {});

/** A new step, which the first agent does after the last step. */
export const newStep = (w: Workflow, name: string): WorkflowStep => create(WorkflowStepSchema, { id: newId('step', identifiers(w)), name, agent: w.agents[0]?.id ?? '',
  after: w.steps.length ? [w.steps[w.steps.length - 1]!.id] : [] });
/** A new place for an agent. */
export const newAgent = (w: Workflow, profile: string): WorkflowAgent => {
  const taken = new Set(w.agents.map((a) => a.id));
  return create(WorkflowAgentSchema, { id: taken.has(profile) ? newId('agent', taken) : profile, profile, folder: AgentFolder.OWN, work: AgentWork.BUILD, workArea: ModelWorkArea.BACKEND });
};
export const newRequirement = (action: string): WorkflowRequirement => create(WorkflowRequirementSchema, { action });
/** An identifier from a name: lower-case letters, digits and dashes. */
export const idFrom = (name: string): string => name.toLowerCase().normalize('NFKD').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 64);
export const copyProfile = (p: AgentProfile): AgentProfile => clone(AgentProfileSchema, p);
export const sameProfile = (a: AgentProfile, b: AgentProfile): boolean => equals(AgentProfileSchema, a, b);
/** A definition as lines, for a comparison of two versions. */
export function textOf(d: Definition): string {
  if (d.case === 'workflow') return JSON.stringify(toJson(WorkflowSchema, d.value), null, 2);
  const p = d.value;
  return [`name: ${p.name}`, `purpose: ${p.purpose}`, `label: ${p.label}`, 'tools:', ...p.tools.map((x) => '  - ' + x), 'permissions:', ...p.permissions.map((x) => '  - ' + x), '', p.prompt].join('\n');
}
