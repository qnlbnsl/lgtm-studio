// Sample workflow definitions and their histories. The engine also runs in the browser.
import { clone, create, fromJson, toJson, type JsonValue } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole } from '@lgtm/api/agents';
import { MoveActor, PhaseScope, ReviewVendorRule, SprintLane, WorkflowBlockSchema, WorkflowMoveSchema, WorkflowPhaseSchema, WorkflowSchema, type Workflow } from '@lgtm/api/work';
import { WorkflowScope, WorkflowService } from '@lgtm/api/workflows';
import shippedFile from '../../../../../server/internal/workflow/build-loop.json' with { type: 'json' };
import { sampleProjects, sampleRepositories } from './identifiers.ts';

const bytes = (text: string) => new TextEncoder().encode(text).length;
const line = (text: string) => !!text.trim() && bytes(text) <= 256 && !/[\x00-\x1f\x7f]/.test(text);
const text = (value: string) => bytes(value) <= 24 * 1024 && !/[\x00-\x08\x0b-\x1f\x7f]/.test(value);
const identifier = (id: string) => bytes(id) <= 64 && /^[a-z][a-z0-9_-]*$/.test(id);
const scopeWords = (scope: PhaseScope) => scope === PhaseScope.PROJECT ? 'the project' : 'a sprint';
const gates = new Map([['end_result_agreed', PhaseScope.PROJECT], ['tasks_done', PhaseScope.SPRINT], ['review_closed', PhaseScope.SPRINT], ['fix_users_cannot_see', PhaseScope.SPRINT]]);

/** Mirrors the checks and sentences in the Go workflow and gates packages. */
export function problemsOf(w: Workflow | undefined): string[] {
  if (!w) return ['The workflow is empty.'];
  const problems: string[] = [];
  const add = (reason: string) => problems.push(reason);
  if (w.version !== 1) add("The workflow's version must be 1.");
  if (!line(w.name)) add("The workflow's name is missing or not valid.");
  if (!w.phases.length || w.phases.length > 64) add('The workflow must have from 1 to 64 phases.');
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
        if (![AgentRole.PROJECT_LEAD, AgentRole.TEAM_LEAD, AgentRole.BUILDER, AgentRole.TEST_WRITER, AgentRole.REVIEWER].includes(b.role)) add(`The block "${b.id}" names no role that does work of a project.`);
        if (!text(b.steps)) add(`The steps of the block "${b.id}" are not valid text.`);
      });
      if (p.blocks.length && total > 24 * 1024) add(`The steps of the phase "${p.id}" and its blocks are longer than 24576 bytes together.`);
    }
    phases.set(p.id, p.scope);
    if (p.first) firsts.set(p.scope, (firsts.get(p.scope) ?? 0) + 1);
  });
  for (const scope of [PhaseScope.PROJECT, PhaseScope.SPRINT]) {
    const has = [...phases.values()].includes(scope);
    if (!has && scope === PhaseScope.SPRINT) add('The workflow has no phase of a sprint.');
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
  if (!w.settings) add('The workflow has no settings.');
  else {
    if (![ReviewVendorRule.OTHER_PREFERRED, ReviewVendorRule.OTHER_REQUIRED, ReviewVendorRule.ANY].includes(w.settings.reviewVendor)) add('The settings name no rule for the vendor of a reviewer.');
    if (w.settings.stuckSharePercent > 100) add("The settings' share of a stuck statement is more than 100 percent.");
  }
  if (bytes(JSON.stringify(toJson(WorkflowSchema, w), null, 2) + '\n') > 192 * 1024) add('The workflow file is larger than 196608 bytes.');
  return problems;
}

interface Kept { version: number; savedAt: number; workflow: Workflow }
const INITIAL_FOLDER = '/srv/lgtm/workflows';
const SERVICE = 'service:';

export function workflowSample(worst = false, now = Date.now()) {
  const shipped = fromJson(WorkflowSchema, shippedFile as JsonValue);
  const edit = (base: Workflow, change: (w: Workflow) => void) => { const w = clone(WorkflowSchema, base); change(w); return w; };
  const history = (count: number, make: (version: number) => Workflow): Kept[] => Array.from({ length: count }, (_, i) => ({ version: i + 1, savedAt: now - (count - i) * 26 * 3_600_000, workflow: make(i + 1) }));
  const server = history(4, (version) => edit(shipped, (w) => {
    if (version >= 3) w.settings!.planReview = false;
    if (version >= 4) w.name = 'Build loop (Acme)';
  }));
  const payments = history(2, (version) => edit(server.at(-1)!.workflow, (w) => {
    w.name = 'Payments loop';
    w.phases.splice(w.phases.findIndex((p) => p.id === 'handover'), 0, create(WorkflowPhaseSchema, {
      id: 'security', name: 'Security review', scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW,
      steps: 'Read the threat model, review payment changes, and close every finding before handover.',
      blocks: [
        { id: 'threat-model', name: 'Threat model', role: AgentRole.REVIEWER, steps: 'Check payment boundaries and record security findings.' },
        { id: 'fix-findings', name: 'Fix findings', role: AgentRole.BUILDER, steps: 'Fix each finding and add a regression check.' },
      ],
    }));
    for (const move of w.moves) if (move.fromPhaseId === 'review' && move.toPhaseId === 'handover') move.toPhaseId = 'security';
    w.moves.push(create(WorkflowMoveSchema, { fromPhaseId: 'security', toPhaseId: 'handover', by: MoveActor.LEAD, label: 'Findings closed', gate: version === 2 ? 'end_result_agreed' : '' }));
  }));
  const places = new Map<string, Kept[]>([[SERVICE + INITIAL_FOLDER, server], ['billing-api', payments]]);
  const broken = new Set(['atlas-docs']);
  const repositories: { id: string; name: string; letters: string; mainBranch: string }[] = Object.values(sampleRepositories).map((r) => ({ ...r }));
  const projects: { repositoryId: string; archived?: boolean }[] = Object.values(sampleProjects);
  if (worst) {
    const large = edit(server.at(-1)!.workflow, (w) => {
      w.name = 'Build loop (Acme)';
      for (let i = 0; w.phases.length < 14; i++) w.phases.push(create(WorkflowPhaseSchema, { id: `extra-${i}`, name: `Integration check ${i + 1}`, scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW }));
      // Pad the brief's example to exercise its stated 82-character limit.
      w.phases[4]!.name = 'Integration and contract verification across every mobile and desktop client'.padEnd(82, '.');
      w.phases[4]!.steps = '';
      w.phases[4]!.blocks = Array.from({ length: 32 }, (_, i) => create(WorkflowBlockSchema, { id: `check-${i}`, name: i === 0 ? 'Q' : `Contract check ${i + 1}`, role: AgentRole.REVIEWER, steps: 'Check the contract and record the result.' }));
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
    places.set(SERVICE + INITIAL_FOLDER, history(20, () => clone(WorkflowSchema, large)));
    for (let i = 0; i < 58; i++) {
      const id = i === 0 ? 'repository-'.padEnd(64, 'x') : `sample-repository-${String(i + 1).padStart(2, '0')}`;
      repositories.push({ id, name: id, letters: `R${i + 1}`, mainBranch: 'main' });
      projects.push({ repositoryId: id });
      places.set(id, history(20, () => edit(large, (w) => { w.name = `Build loop (${id})`; })));
    }
  }
  return { shipped, places, broken, repositories, projects };
}

/** Each engine owns its histories; registering its routes again preserves its edits. */
export function sampleWorkflows(worst = false) {
  const sample = workflowSample(worst);
  let folder = INITIAL_FOLDER;
  const latest = (place: string) => sample.places.get(place)?.at(-1);
  const invalid = () => new ConnectError('The request is not valid.', Code.InvalidArgument);
  const placeOf = (req: { scope: WorkflowScope; repositoryId?: string; folder?: string }) => {
    if (req.scope === WorkflowScope.SHIPPED) throw new ConnectError('The default workflow is read-only.', Code.InvalidArgument);
    if (req.scope === WorkflowScope.SERVICE) {
      if (req.repositoryId !== undefined) throw invalid();
      if (req.folder !== undefined && req.folder !== folder) throw new ConnectError('The settings changed since you opened them.', Code.Aborted);
      return SERVICE + folder;
    }
    if (req.scope !== WorkflowScope.REPOSITORY || !req.repositoryId || req.folder !== undefined) throw invalid();
    if (!sample.repositories.some((r) => r.id === req.repositoryId)) throw new ConnectError('The repository was not found.', Code.NotFound);
    return req.repositoryId;
  };
  function register(router: ConnectRouter, needSession: (ctx: HandlerContext) => void) {
    router.service(WorkflowService, {
      listWorkflows(_req, ctx) {
        needSession(ctx);
        const service = latest(SERVICE + folder);
        const active = sample.projects.filter((p) => !p.archived);
        const own = (id: string) => !!latest(id) && !sample.broken.has(id);
        const fallback = active.filter((p) => !own(p.repositoryId)).length;
        const entries = [{ scope: WorkflowScope.SHIPPED, name: sample.shipped.name, projects: service ? 0 : fallback, version: 0 }];
        const overrides = [
          ...(service ? [{ scope: WorkflowScope.SERVICE, name: service.workflow.name, projects: fallback, version: service.version, savedAt: timestampFromMs(service.savedAt) }] : []),
          ...sample.repositories.filter((r) => latest(r.id) || sample.broken.has(r.id)).sort((a, b) => a.id.localeCompare(b.id)).map((r) => {
            const kept = latest(r.id);
            return { scope: WorkflowScope.REPOSITORY, repositoryId: r.id, name: sample.broken.has(r.id) ? '' : kept!.workflow.name,
              projects: own(r.id) ? active.filter((p) => p.repositoryId === r.id).length : 0, version: kept?.version ?? 0,
              savedAt: timestampFromMs(kept?.savedAt ?? Date.now()) };
          }),
        ];
        return { entries: [...entries, ...overrides], folder };
      },
      getWorkflowDefinition(req, ctx) {
        needSession(ctx);
        if (req.scope === WorkflowScope.SHIPPED) {
          if (req.repositoryId !== undefined || req.folder !== undefined || (req.version ?? 0) !== 0) throw invalid();
          return { workflow: clone(WorkflowSchema, sample.shipped) };
        }
        const place = placeOf(req);
        if (sample.broken.has(place)) throw new ConnectError('The workflow is not valid.', Code.FailedPrecondition);
        const kept = sample.places.get(place);
        if (!kept?.length) throw new ConnectError('The workflow was not found.', Code.NotFound);
        const one = req.version === undefined ? kept.at(-1)! : kept.find((k) => k.version === req.version);
        if (!one) throw new ConnectError('That version is no longer kept.', Code.NotFound);
        return { workflow: clone(WorkflowSchema, one.workflow), version: one.version, folder: req.scope === WorkflowScope.SERVICE ? folder : '',
          versions: [...kept].reverse().map((k) => ({ version: k.version, savedAt: timestampFromMs(k.savedAt) })) };
      },
      validateWorkflow(req, ctx) { needSession(ctx); return { problems: problemsOf(req.workflow).map((reason) => ({ reason })) }; },
      saveWorkflow(req, ctx) {
        needSession(ctx);
        const place = placeOf(req);
        if (problemsOf(req.workflow).length) throw new ConnectError('The workflow is not valid.', Code.InvalidArgument);
        if ((latest(place)?.version ?? 0) !== req.baseVersion) throw new ConnectError('The workflow changed since you opened it.', Code.Aborted);
        const version = req.baseVersion + 1;
        const kept = sample.places.get(place) ?? [];
        sample.places.set(place, [...kept, { version, savedAt: Date.now(), workflow: clone(WorkflowSchema, req.workflow!) }].slice(-20));
        sample.broken.delete(place);
        return { version };
      },
      deleteWorkflow(req, ctx) { needSession(ctx); const place = placeOf(req); sample.places.delete(place); sample.broken.delete(place); return {}; },
      setWorkflowFolder(req, ctx) {
        needSession(ctx);
        if (!req.folder.startsWith('/') || bytes(req.folder) > 4096 || /[\x00-\x1f\x7f-\x9f]/.test(req.folder)) throw invalid();
        if (req.baseFolder !== folder) throw new ConnectError('The settings changed since you opened them.', Code.Aborted);
        const parts: string[] = [];
        for (const part of req.folder.split('/')) { if (part === '..') parts.pop(); else if (part && part !== '.') parts.push(part); }
        folder = '/' + parts.join('/');
        return { folder };
      },
    });
  }
  return { register, repositories: sample.repositories };
}
