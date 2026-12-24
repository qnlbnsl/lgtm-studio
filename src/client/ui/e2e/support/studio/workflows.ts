// Sample workflow definitions and their histories. The engine also runs in the browser.
import { clone, create, fromJson, toJson, type JsonValue } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { MoveActor, PhaseScope, ReviewVendorRule, SprintLane, WorkflowBlockSchema, WorkflowMoveSchema, WorkflowPhaseSchema, WorkflowSchema, type Workflow } from '@lgtm/api/work';
import {
  AgentProfileSchema, DefinitionDecision, DefinitionKind, DefinitionScope, DefinitionState, SuggestedChangeState, WorkflowService,
  type AgentProfile, type DefinitionCause, type DefinitionRef, type SuggestedChangeReceiver, type WorkflowDiagnostic, type WorkflowRun,
} from '@lgtm/api/workflows';
import shippedFile from '../../../../../server/internal/workflow/shipped/build-loop.json' with { type: 'json' };
import { sampleRepositories } from './identifiers.ts';

const bytes = (text: string) => new TextEncoder().encode(text).length;
const line = (text: string) => !!text.trim() && bytes(text) <= 256 && !/[\x00-\x1f\x7f]/.test(text);
const text = (value: string) => bytes(value) <= 24 * 1024 && !/[\x00-\x08\x0b-\x1f\x7f]/.test(value);
const identifier = (id: string) => bytes(id) <= 64 && /^[a-z][a-z0-9_-]*$/.test(id);
const scopeWords = (scope: PhaseScope) => scope === PhaseScope.PROJECT ? 'the project' : 'a sprint';
const gates = new Map([['end_result_agreed', PhaseScope.PROJECT], ['tasks_done', PhaseScope.SPRINT], ['review_closed', PhaseScope.SPRINT], ['fix_users_cannot_see', PhaseScope.SPRINT]]);

/** Mirrors the checks and sentences in the Go workflow and gates packages. */
function problemsOf(w: Workflow | undefined): string[] {
  if (!w) return ['The workflow is empty.'];
  const problems: string[] = [];
  const add = (reason: string) => problems.push(reason);
  if (w.version !== 1) add("The workflow's version must be 1.");
  if (!line(w.name)) add("The workflow's name is missing or not valid.");
  if (w.phases.length > 64) add('The workflow has more than 64 phases.');
  if (!w.phases.length && !w.steps.length) add('The workflow has neither a phase nor a step.');
  const phases = new Map<string, PhaseScope>();
  const firsts = new Map<PhaseScope, number>();
  const blocks = new Map<string, string>();
  w.phases.forEach((p, i) => {
    if (!identifier(p.id)) { add(`Phase ${i + 1} has an identifier that is not valid.`); return; }
    if (phases.has(p.id)) { add(`Phase ${i + 1} repeats the identifier "${p.id}".`); return; }
    if (!line(p.name)) add(`The phase "${p.id}" has a name that is missing or not valid.`);
    if (![PhaseScope.PROJECT, PhaseScope.SPRINT].includes(p.scope)) add(`The phase "${p.id}" has no scope.`);
    if (![SprintLane.PLANNED, SprintLane.IN_PROGRESS, SprintLane.REVIEW, SprintLane.DONE].includes(p.lane)) add(`The phase "${p.id}" has no lane.`);
    if (!text(p.steps)) add(`The steps of the phase "${p.id}" are longer than 24576 bytes or not valid text.`);
    if (p.blocks.length > 32) add(`The phase "${p.id}" has more than 32 blocks.`);
    else {
      let total = bytes(p.steps);
      p.blocks.forEach((b, j) => {
        total += bytes(b.steps);
        if (!identifier(b.id)) { add(`Block ${j + 1} of the phase "${p.id}" has an identifier that is not valid.`); return; }
        if (blocks.has(b.id)) { add(`Block ${j + 1} of the phase "${p.id}" repeats the identifier "${b.id}".`); return; }
        blocks.set(b.id, p.id);
        if (!line(b.name)) add(`The block "${b.id}" has a name that is missing or not valid.`);
        if (!w.agents.some((a) => a.id === b.agent)) add(`The block "${b.id}" names an agent that the workflow does not have.`);
        if (!text(b.steps)) add(`The steps of the block "${b.id}" are not valid text.`);
      });
      if (p.blocks.length && total > 24 * 1024) add(`The steps of the phase "${p.id}" and its blocks are longer than 24576 bytes together.`);
    }
    phases.set(p.id, p.scope);
    if (p.first) firsts.set(p.scope, (firsts.get(p.scope) ?? 0) + 1);
  });
  for (const scope of [PhaseScope.PROJECT, PhaseScope.SPRINT]) {
    const has = [...phases.values()].includes(scope);
    if (!has && scope === PhaseScope.SPRINT && w.phases.length) add('The workflow has no phase of a sprint.');
    if (has && firsts.get(scope) !== 1) add(`The phases of ${scopeWords(scope)} must have exactly one first phase.`);
  }
  if (w.moves.length > 256) add('The workflow has more than 256 moves.');
  const moves = new Set<string>();
  w.moves.forEach((m, i) => {
    const prefix = `Move ${i + 1}`;
    const from = phases.get(m.fromPhaseId);
    const to = phases.get(m.toPhaseId);
    if (from === undefined || to === undefined) { add(`${prefix} names a phase that the workflow does not have.`); return; }
    if (m.fromPhaseId === m.toPhaseId) { add(`${prefix} leaves and enters the same phase.`); return; }
    if (from !== to) { add(`${prefix} joins a phase of the project and a phase of a sprint.`); return; }
    if ((m.fromBlockId && blocks.get(m.fromBlockId) !== m.fromPhaseId) || (m.toBlockId && blocks.get(m.toBlockId) !== m.toPhaseId)) { add(`${prefix} names a block that its phase does not have.`); return; }
    if (![MoveActor.LEAD, MoveActor.OWNER].includes(m.by)) { add(`${prefix} names neither the lead nor the owner.`); return; }
    if (m.gate) {
      const own = gates.get(m.gate);
      if (own === undefined) { add(`${prefix} names a gate that the server does not know.`); return; }
      if (own !== from) { add(`${prefix} names a gate of ${scopeWords(own)} on a move of ${scopeWords(from)}.`); return; }
    }
    if (!line(m.label)) { add(`${prefix} has a label that is missing or not valid.`); return; }
    const key = JSON.stringify([m.fromPhaseId, m.toPhaseId, m.by]);
    if (moves.has(key)) add(`${prefix} repeats an earlier move.`);
    moves.add(key);
  });
  if (!w.settings && w.phases.length) add('The workflow has no settings.');
  else if (w.settings) {
    if (![ReviewVendorRule.OTHER_PREFERRED, ReviewVendorRule.OTHER_REQUIRED, ReviewVendorRule.ANY].includes(w.settings.reviewVendor)) add('The settings name no rule for the vendor of a reviewer.');
    if (w.settings.stuckSharePercent > 100) add("The settings' share of a stuck statement is more than 100 percent.");
  }
  if (bytes(JSON.stringify(toJson(WorkflowSchema, w), null, 2) + '\n') > 192 * 1024) add('The workflow file is larger than 196608 bytes.');
  return problems;
}

export interface Kept { version: number; savedAt: number; workflow?: Workflow; profile?: AgentProfile; state?: DefinitionState; sourceCommit?: string; runningAgents?: number; cause?: DefinitionCause; before?: AgentProfile; received?: Partial<SuggestedChangeReceiver>[];
  /** What a commit has beside the content, such as a comment: another form is another file. */
  form?: string; uses?: { ref: Pick<DefinitionRef, 'kind' | 'scope' | 'repositoryId' | 'id'>; version: number }[]; starts?: { ref: Pick<DefinitionRef, 'kind' | 'scope' | 'repositoryId' | 'id'>; version: number }[];
  blockers?: { version: { ref: Pick<DefinitionRef, 'kind' | 'scope' | 'repositoryId' | 'id'>; version: number }; state?: DefinitionState; problem?: string }[] }
type Content = Pick<Kept, 'profile' | 'workflow'>;
/** The owner's version of the build loop. A repository's own is kept under the repository's identifier. */
export const SERVICE = 'service';

export function workflowSample(worst = false, now = Date.now()) {
  const shipped = fromJson(WorkflowSchema, shippedFile as JsonValue);
  const edit = (base: Workflow, change: (w: Workflow) => void) => { const w = clone(WorkflowSchema, base); change(w); return w; };
  const history = (count: number, make: (version: number) => Workflow): (Kept & { workflow: Workflow })[] => Array.from({ length: count }, (_, i) => ({ version: i + 1, savedAt: now - (count - i) * 26 * 3_600_000, workflow: make(i + 1) }));
  const server = history(4, (version) => edit(shipped, (w) => {
    if (version >= 3) w.settings!.planReview = false;
    if (version >= 4) w.name = 'Build loop (Acme)';
  }));
  const payments = history(2, (version) => edit(server.at(-1)!.workflow!, (w) => {
    w.name = 'Payments loop';
    w.phases.splice(w.phases.findIndex((p) => p.id === 'handover'), 0, create(WorkflowPhaseSchema, {
      id: 'security', name: 'Security review', scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW,
      steps: 'Read the threat model, review payment changes, and close every finding before handover.',
      blocks: [
        { id: 'threat-model', name: 'Threat model', agent: 'reviewer', steps: 'Check payment boundaries and record security findings.' },
        { id: 'fix-findings', name: 'Fix findings', agent: 'builder', steps: 'Fix each finding and add a regression check.' },
      ],
    }));
    for (const move of w.moves) if (move.fromPhaseId === 'review' && move.toPhaseId === 'handover') move.toPhaseId = 'security';
    w.moves.push(create(WorkflowMoveSchema, { fromPhaseId: 'security', toPhaseId: 'handover', by: MoveActor.LEAD, label: 'Findings closed', gate: version === 2 ? 'end_result_agreed' : '' }));
  }));
  const places = new Map<string, (Kept & { workflow: Workflow })[]>([[SERVICE, server], ['billing-api', payments]]);
  const repositories: { id: string; name: string; letters: string; mainBranch: string }[] = Object.values(sampleRepositories).map((r) => ({ ...r }));
  if (worst) {
    const large = edit(server.at(-1)!.workflow!, (w) => {
      w.name = 'Build loop (Acme)';
      for (let i = 0; w.phases.length < 14; i++) w.phases.push(create(WorkflowPhaseSchema, { id: `extra-${i}`, name: `Integration check ${i + 1}`, scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW }));
      // Pad the brief's example to exercise its stated 82-character limit.
      w.phases[4]!.name = 'Integration and contract verification across every mobile and desktop client'.padEnd(82, '.');
      w.phases[4]!.steps = '';
      w.phases[4]!.blocks = Array.from({ length: 32 }, (_, i) => create(WorkflowBlockSchema, { id: `check-${i}`, name: i === 0 ? 'Q' : `Contract check ${i + 1}`, agent: 'reviewer', steps: 'Check the contract and record the result.' }));
      w.phases[5]!.steps = 'a'.repeat(Math.round(23.9 * 1024));
      w.phases[6]!.steps = 'b'.repeat(Math.round(24.1 * 1024));
      const sprint = w.phases.filter((p) => p.scope === PhaseScope.SPRINT);
      w.moves = [];
      for (const from of sprint.slice(0, -1)) {
        for (const to of sprint) {
          if (from.id === to.id) continue;
          if (w.moves.filter((m) => m.fromPhaseId === from.id).length === (from === sprint[0] ? 9 : 4)) break;
          w.moves.push(create(WorkflowMoveSchema, { fromPhaseId: from.id, toPhaseId: to.id, by: MoveActor.LEAD, label: `Continue to ${to.name}` }));
          if (w.moves.length === 40) break;
        }
        if (w.moves.length === 40) break;
      }
    });
    places.set(SERVICE, history(20, () => clone(WorkflowSchema, large)));
    for (let i = 0; i < 58; i++) {
      const id = i === 0 ? 'repository-'.padEnd(64, 'x') : `sample-repository-${String(i + 1).padStart(2, '0')}`;
      repositories.push({ id, name: id, letters: `R${i + 1}`, mainBranch: 'main' });
      places.set(id, history(20, () => edit(large, (w) => { w.name = `Build loop (${id})`; })));
    }
  }
  return { shipped, places, repositories };
}

const profile = (id: string, name: string, tools: string[], permissions: string[]) => ({ id, name, purpose: `${name} of the sample`, label: name, prompt: `You are the ${name.toLowerCase()}.`, tools, permissions });
export const sampleProfiles = [
  profile('lead', 'Project lead', ['start_worker', 'return_result'], ['agents.start', 'repository.read', 'result.return']),
  profile('builder', 'Builder', ['return_result'], ['repository.read', 'repository.write', 'result.return']),
  profile('test-writer', 'Test writer', ['return_result'], ['repository.read', 'repository.write', 'result.return']),
  profile('reviewer', 'Reviewer', ['return_result'], ['repository.read', 'result.return']),
];
const sampleActions = [
  { tool: '', permission: 'repository.read', description: 'Reads the files of its folder' }, { tool: '', permission: 'repository.write', description: 'Changes the files of its folder' },
  { tool: 'start_worker', permission: 'agents.start', description: 'Starts agents' }, { tool: 'return_result', permission: 'result.return', description: 'Returns the result of its step' },
  { tool: 'run_tests', permission: 'tests.run', description: 'Runs the tests' },
];

/** Where the version histories of one definition are kept. */
export const definitionKey = (ref: Pick<DefinitionRef, 'kind' | 'scope' | 'repositoryId' | 'id'>): string =>
  ref.kind === DefinitionKind.WORKFLOW && ref.id === 'build-loop' ? ref.repositoryId || SERVICE : [ref.kind, ref.repositoryId, ref.id].join('/');

export interface DefinitionStore {
  shipped: () => Workflow; places: Map<string, Kept[]>; repositories: { id: string }[]; now?: () => number; choices?: Map<string, string>;
  diagnostics?: (w: Workflow) => Partial<WorkflowDiagnostic>[]; proposals?: Map<string, { kept: Kept; ref: Pick<DefinitionRef, 'kind' | 'id'> }>; run?: () => Partial<WorkflowRun> | undefined;
  /** The definitions of which the files are written and wait for a commit. */
  written?: Set<string>;
  /** The files of the main checkouts that are not the ones of the active versions, by repository and path. Undefined for a missing file. */
  checkout?: Map<string, string | undefined>;
  called?: (method: string, ctx: HandlerContext, body: Record<string, unknown>) => void;
}

/** Answers the definitions, their versions and the run from one store, as the server does. */
export function definitionRoutes(store: DefinitionStore) {
  const { places } = store;
  const invalid = () => new ConnectError('The request is not valid.', Code.InvalidArgument);
  const missing = () => new ConnectError('The definition or this version of it was not found.', Code.NotFound);
  const latest = (key: string) => [...places.get(key) ?? []].reverse().find((k) => (k.state ?? DefinitionState.APPROVED) === DefinitionState.APPROVED);
  const digest = (value: unknown) => { let h = 0; for (const c of JSON.stringify(value) ?? '') h = (Math.imul(h, 31) + c.charCodeAt(0)) | 0; return new TextEncoder().encode(String(h >>> 0)); };
  const mark = (k: { profile?: AgentProfile | undefined; workflow?: Workflow | undefined }) => digest(k.profile ? toJson(AgentProfileSchema, k.profile) : toJson(WorkflowSchema, k.workflow!));
  const waits = (k: Kept) => k.state === DefinitionState.PROPOSED && !k.sourceCommit;
  // The profile that a change with a cause starts from, as the server finds it.
  const draftOf = (ref: DefinitionRef) => {
    const key = own(ref), mine = [...places.get(key) ?? []].reverse().find((k) => waits(k) || (k.state ?? DefinitionState.APPROVED) === DefinitionState.APPROVED);
    if (mine) return { ref, version: mine.version, profile: mine.profile! };
    const global = { ...ref, scope: DefinitionScope.GLOBAL, repositoryId: '' }, wider = latest(definitionKey(global));
    if (wider) return { ref: global, version: wider.version, profile: wider.profile! };
    const shipped = sampleProfiles.find((p) => p.id === ref.id);
    if (!shipped) throw missing();
    return { ref: { ...global, scope: DefinitionScope.SHIPPED }, version: 0, profile: create(AgentProfileSchema, shipped) };
  };
  const textsOf = (ref: Pick<DefinitionRef, 'id'>, { profile: p, workflow }: Content): Record<string, string> => p ? {
    [`.lgtm/agents/${ref.id}/agent.yaml`]: [`name: ${p.name}`, `purpose: ${p.purpose}`, 'permissions:', ...p.permissions.map((x) => `  - ${x}`)].join('\n'),
    [`.lgtm/agents/${ref.id}/prompt.md`]: p.prompt,
  } : { [`.lgtm/workflows/${ref.id}.json`]: JSON.stringify(toJson(WorkflowSchema, workflow!), null, 2) };
  // The checkout has the files of the active version, except where a write or a person changed them.
  const checkout = store.checkout ??= new Map();
  const at = (ref: Pick<DefinitionRef, 'id' | 'repositoryId'>, path: string) => `${ref.repositoryId}:${path}`;
  const filesOf = (ref: DefinitionRef, next: Content) => {
    if (ref.scope !== DefinitionScope.REPOSITORY) return {};
    const active = latest(definitionKey(ref)), old: Record<string, string> = active ? textsOf(ref, active) : {}, now = textsOf(ref, next);
    const found = Object.fromEntries(Object.keys(now).map((path) => [path, checkout.has(at(ref, path)) ? checkout.get(at(ref, path)) : old[path]]));
    return { files: Object.entries(now).flatMap(([path, content]) => found[path] === content ? [] : [{ path, content, ...(found[path] !== undefined && { before: found[path] }) }]), filesSha256: digest([found, now]) };
  };
  const write = (ref: DefinitionRef, next: Content, shown: Uint8Array) => {
    if (ref.scope !== DefinitionScope.REPOSITORY) return;
    if (String(filesOf(ref, next).filesSha256) !== String(shown)) throw new ConnectError("The repository's files changed since the page read them. Studio wrote nothing.", Code.Aborted);
    for (const [path, content] of Object.entries(textsOf(ref, next))) checkout.set(at(ref, path), content);
  };
  const wire = (k: Kept) => ({ version: k.version, state: k.state ?? DefinitionState.APPROVED, savedAt: timestampFromMs(k.savedAt), sourceCommit: k.sourceCommit ?? '', runningAgents: k.runningAgents ?? 0, ...(k.cause && { cause: k.cause }), sha256: mark(k) });
  // The version that new runs of a repository use: its own, the global one or the shipped one.
  const inForce = (ref: Pick<DefinitionRef, 'kind' | 'scope' | 'repositoryId' | 'id'>, shipped = false) => {
    const global = { ...ref, scope: DefinitionScope.GLOBAL, repositoryId: '' };
    if (!shipped) for (const at of [ref, global]) { const kept = latest(definitionKey(at)); if (kept) return { ref: at, version: kept.version, profile: kept.profile, workflow: kept.workflow }; }
    const profile = ref.kind === DefinitionKind.AGENT ? sampleProfiles.find((p) => p.id === ref.id) : undefined;
    if (ref.kind === DefinitionKind.WORKFLOW && ref.id === 'build-loop') return { ref: { ...global, scope: DefinitionScope.SHIPPED }, version: 0, profile: undefined, workflow: create(WorkflowSchema, store.shipped()) };
    return profile ? { ref: { ...global, scope: DefinitionScope.SHIPPED }, version: 0, profile: create(AgentProfileSchema, profile), workflow: undefined } : undefined;
  };
  // The version that the next save starts from.
  const baseOf = (ref: DefinitionRef) => {
    const key = definitionKey(ref), mine = (places.get(key) ?? []).find((k) => k.state === DefinitionState.PROPOSED) ?? latest(key), from = mine ? { ref: refOf(key), ...mine } : inForce(ref);
    return from && { base: { ref: from.ref, version: from.version }, baseSha256: mark(from) };
  };
  const sameBase = (ref: DefinitionRef, req: { base?: { ref?: { scope: number } | undefined; version: number } | undefined; baseSha256: Uint8Array }) => {
    const now = baseOf(ref);
    return now?.base.ref.scope === req.base?.ref?.scope && now?.base.version === req.base?.version && String(now?.baseSha256 ?? '') === String(req.baseSha256);
  };
  // A proposed version names what its approval puts in force, with the workflows and profiles of the same commit.
  const wireAt = (key: string, k: Kept) => {
    if (k.state !== DefinitionState.PROPOSED) return wire(k);
    const mine = refOf(key), names = (w: Kept, id: string) => !!w.workflow?.agents.some((a) => a.profile === id);
    const others = k.sourceCommit ? [...places].flatMap(([other, list]) => list.filter((o) => {
      const ref = refOf(other);
      return other !== key && ref.repositoryId === mine.repositoryId && o.state === DefinitionState.PROPOSED && o.sourceCommit === k.sourceCommit && (names(k, ref.id) || names(o, mine.id));
    }).map((o) => ({ ref: refOf(other), version: o.version }))) : [];
    return { ...wire(k), replaces: [{ ref: mine, version: k.version }, ...others].map((version) => { const now = inForce(version.ref); const kept = places.get(definitionKey(version.ref))!.find((o) => o.version === version.version)!;
      return { version, ...(now && { active: { ref: now.ref, version: now.version }, activeSha256: mark(now) }), sourceCommit: kept.sourceCommit ?? '', filesSha256: digest([textsOf(version.ref, kept), kept.form ?? '']), uses: kept.uses ?? [] }; }), blockers: k.blockers ?? [], starts: k.starts ?? [] };
  };
  const refOf = (key: string): Pick<DefinitionRef, 'kind' | 'scope' | 'repositoryId' | 'id'> => {
    const [kind, repositoryId, id] = key === SERVICE ? [2, '', 'build-loop'] : key.includes('/') ? key.split('/') as [string, string, string] : [2, key, 'build-loop'];
    return { kind: Number(kind), scope: repositoryId ? DefinitionScope.REPOSITORY : DefinitionScope.GLOBAL, repositoryId: repositoryId!, id: id! };
  };
  const nameOf = (k: Kept) => (k.workflow ?? k.profile)!.name;
  const activeOf = (ref: DefinitionRef) => {
    const now = inForce(ref);
    return now?.profile ? { active: { case: 'activeProfile' as const, value: now.profile } } : now?.workflow ? { active: { case: 'activeWorkflow' as const, value: now.workflow } } : {};
  };
  const own = (ref: DefinitionRef | undefined): string => {
    if (!ref) throw invalid();
    if (ref.scope === DefinitionScope.SHIPPED) throw new ConnectError('A shipped definition cannot be changed. Save a global one with the same identifier.', Code.FailedPrecondition);
    if ((ref.scope === DefinitionScope.REPOSITORY) !== !!ref.repositoryId) throw invalid();
    if (ref.repositoryId && !store.repositories.some((r) => r.id === ref.repositoryId)) throw new ConnectError('The repository was not found.', Code.NotFound);
    return definitionKey(ref);
  };
  function register(router: ConnectRouter, needSession: (ctx: HandlerContext) => void = () => {}) {
    const call = (method: string, ctx: HandlerContext, body: Record<string, unknown>) => { needSession(ctx); store.called?.(method, ctx, body); };
    router.service(WorkflowService, {
      listDefinitions(_req, ctx) {
        call('listDefinitions', ctx, {});
        const shippedEntry = (kind: DefinitionKind, id: string, name: string, purpose = '') => ({ ref: { kind, scope: DefinitionScope.SHIPPED, id }, name, purpose, runs: 0, current: { state: DefinitionState.APPROVED, sha256: mark(inForce({ kind, scope: DefinitionScope.SHIPPED, repositoryId: '', id }, true)!) } });
        return {
          entries: [shippedEntry(DefinitionKind.WORKFLOW, 'build-loop', store.shipped().name), ...sampleProfiles.map((p) => shippedEntry(DefinitionKind.AGENT, p.id, p.name, p.purpose)),
            ...[...places].flatMap(([key, kept]) => {
              const current = latest(key), proposed = [...kept].reverse().find((k) => k.state === DefinitionState.PROPOSED);
              return current || proposed ? [{ ref: refOf(key), name: nameOf((current ?? proposed)!), purpose: current?.profile?.purpose ?? '', runs: 0, ...(current && { current: wire(current), canBeStarted: !!current.workflow?.steps.length }), ...(proposed && { proposed: wireAt(key, proposed) }) }] : [];
            })],
          choices: [...store.choices ?? []].map(([repositoryId, workflowId]) => ({ repositoryId, workflowId })),
        };
      },
      getDefinition(req, ctx) {
        needSession(ctx);
        if (!req.ref) throw invalid();
        if (req.draft) { const from = draftOf(req.ref); return { definition: { case: 'profile' as const, value: from.profile }, version: { version: from.version, sha256: mark(from) }, base: { ref: from.ref, version: from.version }, baseSha256: mark(from) }; }
        if (req.ref.scope === DefinitionScope.SHIPPED) {
          const p = sampleProfiles.find((x) => x.id === req.ref!.id);
          if (req.ref.kind === DefinitionKind.AGENT) { if (!p) throw missing(); return { definition: { case: 'profile' as const, value: p }, version: {}, versions: [], base: { ref: req.ref }, baseSha256: mark({ profile: create(AgentProfileSchema, p) }) }; }
          return { definition: { case: 'workflow' as const, value: clone(WorkflowSchema, create(WorkflowSchema, store.shipped())) }, version: {}, versions: [], base: { ref: req.ref }, baseSha256: mark({ workflow: create(WorkflowSchema, store.shipped()) }) };
        }
        const key = own(req.ref), kept = places.get(key) ?? [];
        const one = req.version === undefined ? latest(key) ?? kept.at(-1) : kept.find((k) => k.version === req.version);
        if (!one) throw missing();
        return { definition: one.profile ? { case: 'profile' as const, value: one.profile } : { case: 'workflow' as const, value: one.workflow! }, version: wireAt(key, one), versions: [...kept].reverse().map((k) => wireAt(key, k)),
          ...(one.cause && { origin: { cause: one.cause, before: one.before! } }), ...baseOf(req.ref), ...(one.state === DefinitionState.PROPOSED && (waits(one) ? filesOf(req.ref, one) : { files: filesOf(req.ref, one).files })), ...(one.state === DefinitionState.PROPOSED && activeOf(req.ref)) };
      },
      checkDefinition(req, ctx) {
        call('checkDefinition', ctx, { ref: req.ref, [req.definition.case ?? '']: req.definition.value });
        if (req.definition.case === 'profile') return { problems: req.definition.value.prompt.trim() ? [] : ['The profile has no instructions.'], ...filesOf(req.ref!, { profile: req.definition.value }) };
        return { problems: problemsOf(req.definition.value), diagnostics: req.definition.value ? store.diagnostics?.(req.definition.value) ?? [] : [], ...(req.definition.value && filesOf(req.ref!, { workflow: req.definition.value })) };
      },
      saveDefinition(req, ctx) {
        call('saveDefinition', ctx, { ref: req.ref, baseVersion: req.base?.version ?? 0, [req.definition.case ?? '']: req.definition.value, ...(req.cause && { cause: req.cause.cause }) });
        const key = own(req.ref);
        if (req.cause && req.definition.case === 'profile') {
          const from = draftOf(req.ref!), kept = places.get(key) ?? [], inRepository = req.ref!.scope === DefinitionScope.REPOSITORY;
          if (from.ref.scope !== req.base?.ref?.scope || from.version !== req.base.version || String(mark(from)) !== String(req.baseSha256)) throw new ConnectError('The definition changed since you opened it. Open it again.', Code.Aborted);
          const version = Math.max(0, ...kept.map((k) => k.version)) + 1;
          if (inRepository) for (const k of kept) if (k.state === DefinitionState.PROPOSED) k.state = DefinitionState.REJECTED;
          places.set(key, [...kept, { version, savedAt: store.now?.() ?? Date.now(), profile: req.definition.value, cause: req.cause, before: from.profile, ...(inRepository && { state: DefinitionState.PROPOSED }) }]);
          return { version };
        }
        if (req.definition.case === 'workflow' && problemsOf(req.definition.value).length) throw invalid();
        // A repository's save replaces its proposal, or else starts from the active version. It writes the files, and it is only proposed.
        const inRepository = req.ref!.scope === DefinitionScope.REPOSITORY, proposal = (places.get(key) ?? []).find((k) => k.state === DefinitionState.PROPOSED);
        if (!sameBase(req.ref!, req)) throw new ConnectError('The definition changed since you opened it. Open it again.', Code.Aborted);
        const kept = places.get(key) ?? [], version = Math.max(0, ...kept.map((k) => k.version)) + 1;
        const value = req.definition.case === 'profile' ? { profile: req.definition.value } : { workflow: clone(WorkflowSchema, req.definition.value!) };
        write(req.ref!, value, req.filesSha256);
        if (inRepository) { if (proposal) proposal.state = DefinitionState.REJECTED; store.written?.add(key); }
        places.set(key, [...kept, { version, savedAt: store.now?.() ?? Date.now(), ...value, ...(inRepository && { state: DefinitionState.PROPOSED }) }]);
        return { version };
      },
      decideDefinition(req, ctx) {
        call('decideDefinition', ctx, { ref: req.ref, version: req.version, decision: req.decision, replaces: req.replaces });
        const to = { [DefinitionDecision.APPROVE]: DefinitionState.APPROVED, [DefinitionDecision.REJECT]: DefinitionState.REJECTED, [DefinitionDecision.REVOKE]: DefinitionState.REVOKED, [DefinitionDecision.RETIRE]: DefinitionState.RETIRED } as Record<number, DefinitionState>;
        const kept = places.get(own(req.ref));
        if (!kept) throw missing();
        if (req.decision === DefinitionDecision.APPROVE && kept.some((k) => k.version === req.version && waits(k))) throw new ConnectError('The version is not in a commit yet.', Code.FailedPrecondition);
        if (req.decision === DefinitionDecision.APPROVE || req.decision === DefinitionDecision.REJECT) {
          const key = own(req.ref), one = kept.find((k) => k.version === req.version);
          const line = (r: { version?: { ref?: { id: string } | undefined; version: number } | undefined; active?: { ref?: { id: string; scope: number } | undefined; version: number } | undefined; activeSha256?: Uint8Array; sourceCommit?: string; filesSha256?: Uint8Array; uses?: { ref?: { id: string; scope: number } | undefined; version: number }[] }) => [r.activeSha256, r.sourceCommit, r.filesSha256, ...(r.uses ?? []).flatMap((u) => [u.ref?.id, u.ref?.scope, u.version]), r.version?.ref?.id, r.version?.version, r.active?.ref?.scope, r.active?.version].join('/');
          const now = one && one.state === DefinitionState.PROPOSED ? (wireAt(key, one) as { replaces?: Parameters<typeof line>[0][] }).replaces ?? [] : [];
          if (now.map(line).join() !== req.replaces.map(line).join()) throw new ConnectError('The definition changed since you opened it. Open it again.', Code.Aborted);
          if (req.decision === DefinitionDecision.REJECT) { one!.state = DefinitionState.REJECTED; return {}; }
          if (one!.blockers?.length) throw new ConnectError('The version cannot take effect without the rest of its commit.', Code.FailedPrecondition);
          for (const r of now) places.get(definitionKey(r.version!.ref as DefinitionRef))!.find((k) => k.version === r.version!.version)!.state = DefinitionState.APPROVED;
          return {};
        }
        for (const k of kept) if (!req.version || k.version === req.version) { k.state = to[req.decision]!; if (req.decision === DefinitionDecision.REVOKE) k.runningAgents = 0; }
        return {};
      },
      readRepositoryDefinitions(req, ctx) {
        call('readRepositoryDefinitions', ctx, { repositoryId: req.repositoryId });
        const found = store.proposals?.get(req.repositoryId);
        // The commit has the files of a waiting version when they were written before.
        const committed = [...places].flatMap(([key, kept]) => { const one = kept.find(waits); return one && refOf(key).repositoryId === req.repositoryId && store.written?.delete(key) ? [{ key, one }] : []; });
        for (const { one } of committed) one.sourceCommit = 'fedcba9876543210fedcba9876543210fedcba98';
        if (committed.length) return { commit: committed[0]!.one.sourceCommit!, proposed: committed.map(({ key, one }) => ({ ref: refOf(key), name: nameOf(one), proposed: wireAt(key, one) })) };
        if (!found) return { commit: '0123456789abcdef0123456789abcdef01234567' };
        const ref = { ...found.ref, scope: DefinitionScope.REPOSITORY, repositoryId: req.repositoryId };
        places.set(definitionKey(ref), [...places.get(definitionKey(ref)) ?? [], { ...found.kept, state: DefinitionState.PROPOSED }]);
        store.proposals!.delete(req.repositoryId);
        return { commit: found.kept.sourceCommit ?? '', proposed: [{ ref, name: nameOf(found.kept), proposed: wireAt(definitionKey(ref), { ...found.kept, state: DefinitionState.PROPOSED }) }] };
      },
      writeDefinitionFiles(req, ctx) {
        call('writeDefinitionFiles', ctx, { ref: req.ref, version: req.version });
        const one = places.get(own(req.ref))?.find((k) => k.version === req.version && waits(k));
        if (!one) throw new ConnectError('The version does not wait for a commit.', Code.FailedPrecondition);
        write(req.ref!, one, req.filesSha256);
        store.written?.add(definitionKey(req.ref!));
        return {};
      },
      listSuggestedChanges(req, ctx) {
        needSession(ctx);
        const all = [...places].flatMap(([key, kept]) => kept.flatMap((k) => {
          if (k.cause?.cause.case !== 'suggestion') return [];
          const text = k.cause.cause.value.text, has = (one: Kept | undefined) => !!one?.profile?.prompt.includes(text);
          const state = has(latest(key)) ? SuggestedChangeState.ACTIVE : has(kept.find((one) => one.state === DefinitionState.PROPOSED)) ? SuggestedChangeState.PROPOSED : SuggestedChangeState.ENDED;
          return [{ ref: refOf(key), profileName: nameOf(k), change: { ref: refOf(key), version: k.version }, suggestion: k.cause.cause.value, savedAt: timestampFromMs(k.savedAt), state, receivers: (k.received ?? []).slice(req.receiverOffset, req.receiverOffset + 20), received: k.received?.length ?? 0 }];
        }));
        return { changes: req.ref ? all.filter((c) => definitionKey(c.ref) === definitionKey(req.ref!) && c.change.version === req.change?.version) : all };
      },
      listAgentActions(_req, ctx) { needSession(ctx); return { actions: sampleActions }; },
      chooseWorkflow(req, ctx) { call('chooseWorkflow', ctx, { subject: req.subject, workflowId: req.workflowId }); if (req.subject.case === 'repositoryId') store.choices?.set(req.subject.value, req.workflowId); return {}; },
      async *watchWorkflowRun(req, ctx) {
        needSession(ctx);
        const run = store.run?.();
        yield { change: { case: 'all' as const, value: { runs: run ? [{ projectId: req.projectId, ...run }] : [] } } };
        await new Promise<void>((done) => { if (ctx.signal.aborted) done(); else ctx.signal.addEventListener('abort', () => done(), { once: true }); });
      },
      getRunProfile(req, ctx) {
        call('getRunProfile', ctx, { runId: req.runId, agent: req.agent });
        const place = store.run?.()?.agents?.find((a) => a.id === req.agent);
        if (!place?.profile) throw missing();
        const base = sampleProfiles.find((p) => p.id === place.profile!.id) ?? sampleProfiles[0]!;
        return { ref: place.profile, version: place.profileVersion, profile: { ...base, id: place.profile.id, name: place.profileName, prompt: `The text of ${req.runId} for ${req.agent}.` } };
      },
      decideStep(req, ctx) { call('decideStep', ctx, { runId: req.runId, stepId: req.stepId, attempt: req.attempt, approved: req.approved, reason: req.reason }); return {}; },
      retryStep(req, ctx) { call('retryStep', ctx, { runId: req.runId, stepId: req.stepId, attempt: req.attempt }); return {}; },
      cancelQueuedStart(req, ctx) { call('cancelQueuedStart', ctx, { id: req.id }); return {}; },
    });
  }
  return { register };
}

/** Each engine owns its histories; registering its routes again preserves its edits. */
export function sampleWorkflows(worst = false) {
  const sample = workflowSample(worst);
  return { ...definitionRoutes({ shipped: () => sample.shipped, places: sample.places, repositories: sample.repositories }), repositories: sample.repositories };
}
