// The workflows of the build loop on the server (sprint D of the rest of the website).
//
// The server keeps one override for the service and one for each repository, beside the workflow that LGTM Studio
// ships. Each save is a version: a save names the version it edited, and a newer version gets `aborted`. The page reads
// the list, a workflow at a version, and the problems of a draft, and it saves and deletes overrides through here.
import { clone, create, equals } from '@bufbuild/protobuf';
import { randomId } from '../secure-context';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import { AgentRole } from '@lgtm/api/agents';
import {
  MoveActor, PhaseScope, ReviewVendorRule, SprintLane, WorkflowBlockSchema, WorkflowMoveSchema, WorkflowPhaseSchema, WorkflowSchema, WorkflowSettingsSchema,
  type Workflow, type WorkflowBlock, type WorkflowMove, type WorkflowPhase,
} from '@lgtm/api/work';
import {
  WorkflowScope, WorkflowService, type GetWorkflowDefinitionResponse, type ListWorkflowsResponse, type WorkflowEntry,
} from '@lgtm/api/workflows';
import { t } from '../texts';
import { offers } from './api';
import { actionOptions, requestKey } from './agent-actions';
import { captureSession, expireSession, reason, type SessionScope } from './sync';

export { AgentRole, MoveActor, PhaseScope, ReviewVendorRule, SprintLane, WorkflowScope };
export type { GetWorkflowDefinitionResponse, Workflow, WorkflowBlock, WorkflowEntry, WorkflowMove, WorkflowPhase };

/** True when the server answers the workflows of the build loop. */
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

/** A place of a workflow: the shipped one, the service's override, or a repository's. */
export interface WorkflowPlace { scope: WorkflowScope; repositoryId?: string | undefined; folder?: string | undefined }
const placeOf = (p: WorkflowPlace) => ({ scope: p.scope, ...(p.scope === WorkflowScope.REPOSITORY ? { repositoryId: p.repositoryId } :
  p.scope === WorkflowScope.SERVICE && p.folder !== undefined ? { folder: p.folder } : {}) });
const placeKey = (p: WorkflowPlace) => JSON.stringify(placeOf(p));

/** The workflows and the folder of service overrides, after the server checks the files. */
export const listWorkflowSettings = (): Promise<ListWorkflowsResponse> =>
  read((scope, options) => scope.clients.workflows.listWorkflows({}, options));

/** Saves the folder of service overrides on the server. */
export async function setWorkflowFolder(folder: string, baseFolder: string): Promise<void> {
  await change(JSON.stringify(['folder', baseFolder, folder]),
    (scope, options) => scope.clients.workflows.setWorkflowFolder({ folder, baseFolder }, options));
}

/** A workflow at a version, or at its latest, with every kept version. */
export const readWorkflow = (place: WorkflowPlace, version?: number): Promise<GetWorkflowDefinitionResponse> =>
  read((scope, options) => scope.clients.workflows.getWorkflowDefinition({ ...placeOf(place), ...(version !== undefined ? { version } : {}) }, options));

/** Every problem of a draft, each naming its place. Empty for a valid workflow. */
export const validateWorkflow = (workflow: Workflow): Promise<string[]> =>
  read((scope, options) => scope.clients.workflows.validateWorkflow({ workflow }, options)).then((r) => r.problems.map((p) => p.reason));

/** Saves a workflow as the next version of its place. `baseVersion` is the version that the page read, 0 for a new override. */
export async function saveWorkflow(place: WorkflowPlace, baseVersion: number, workflow: Workflow): Promise<number> {
  const intent = `save:${placeKey(place)}:${baseVersion}:${fingerprint(workflow)}`;
  const reply = await change(intent, (scope, options) => scope.clients.workflows.saveWorkflow({ ...placeOf(place), baseVersion, workflow }, options));
  return reply.version;
}

/** Deletes the override of a place. Its projects use the next workflow in the order. */
export async function deleteWorkflow(place: WorkflowPlace): Promise<void> {
  await change('delete:' + placeKey(place), (scope, options) => scope.clients.workflows.deleteWorkflow(placeOf(place), options));
}

// ---- the draft of the editor -------------------------------------------------------------------
/** A copy of a workflow that the editor may change. */
export const copyWorkflow = (w: Workflow): Workflow => clone(WorkflowSchema, w);
/** True when two workflows hold the same content. */
export const sameWorkflow = (a: Workflow, b: Workflow): boolean => equals(WorkflowSchema, a, b);
// A short mark of a draft's content, so that a save of the same draft keeps its request key.
function fingerprint(w: Workflow): string {
  const text = JSON.stringify(w, (_k, v: unknown) => typeof v === 'bigint' ? String(v) : v);
  let h = 0;
  for (let i = 0; i < text.length; i++) h = (Math.imul(h, 31) + text.charCodeAt(i)) | 0;
  return (h >>> 0).toString(36) + ':' + text.length;
}

/** The roles that may do a block: a lead or a worker. */
export const BLOCK_ROLES: AgentRole[] = [AgentRole.PROJECT_LEAD, AgentRole.TEAM_LEAD, AgentRole.BUILDER, AgentRole.TEST_WRITER, AgentRole.REVIEWER];
/** The gate words of the server's fixed list. */
export const GATES = ['end_result_agreed', 'tasks_done', 'review_closed', 'fix_users_cannot_see'] as const;

/** The lead of a phase: the project lead for a phase of the project, the team lead for a phase of a sprint. */
export const leadOf = (phase: WorkflowPhase): AgentRole => phase.scope === PhaseScope.PROJECT ? AgentRole.PROJECT_LEAD : AgentRole.TEAM_LEAD;

/**
 * The blocks of a phase as the server runs them. A phase without blocks is one block: the phase's identifier, name and
 * steps, done by its lead. The block of such a phase is `implicit`.
 */
export function blocksOf(phase: WorkflowPhase): (WorkflowBlock & { implicit?: boolean })[] {
  if (phase.blocks.length) return phase.blocks;
  return [{ ...create(WorkflowBlockSchema, { id: phase.id, name: phase.name, role: leadOf(phase), steps: phase.steps }), implicit: true }];
}

/** A new identifier of the form of a phase's: a lower-case letter, then letters, digits, dashes or underscores. */
export function newId(prefix: 'phase' | 'block', taken: Set<string>): string {
  for (;;) {
    const id = `${prefix}-${randomId().replace(/-/g, '').slice(0, 8)}`;
    if (!taken.has(id)) return id;
  }
}

/** Every identifier of the phases and blocks of a workflow. */
export const identifiers = (w: Workflow): Set<string> => new Set(w.phases.flatMap((p) => [p.id, ...p.blocks.map((b) => b.id)]));

/** A new phase after `after`, in its scope and lane, with one block of a builder. */
export function newPhase(w: Workflow, after: WorkflowPhase | undefined, name: string, blockName: string): WorkflowPhase {
  const taken = identifiers(w);
  const id = newId('phase', taken); taken.add(id);
  return create(WorkflowPhaseSchema, {
    id, name, scope: after?.scope ?? PhaseScope.SPRINT, lane: after?.lane ?? SprintLane.PLANNED, steps: '', first: false,
    blocks: [create(WorkflowBlockSchema, { id: newId('block', taken), name: blockName, role: AgentRole.BUILDER, steps: '' })],
  });
}

/** A new block of a builder. */
export const newBlock = (w: Workflow, name: string): WorkflowBlock => create(WorkflowBlockSchema, { id: newId('block', identifiers(w)), name, role: AgentRole.BUILDER, steps: '' });

/** A new move. A side names a phase, and a block of it or the phase as a whole. */
export const newMove = (from: { phase: string; block: string }, to: { phase: string; block: string }, label: string, by: MoveActor, gate: string): WorkflowMove =>
  create(WorkflowMoveSchema, { fromPhaseId: from.phase, fromBlockId: from.block, toPhaseId: to.phase, toBlockId: to.block, label, by, gate });

/** The settings of a workflow, with the shipped values' shape when the workflow has none. */
export const settingsOf = (w: Workflow) => w.settings ?? create(WorkflowSettingsSchema, {});
