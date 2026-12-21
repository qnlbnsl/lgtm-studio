// What the Import step shows, as plain data. See ./progress.tsx and docs/specs/2026-12-20-import-wizard/mockups/progress.html.
//
// The work of an import project comes from three places that the server already provides:
// - the discovery parts of the project (`importDiscovery`),
// - the sprints of the project, which are its deliverables, with their tasks and their stage in the repository import workflow,
// - the open requests of the project, which are the owner's questions and decisions.
// A sprint measures its progress in tasks. A discovery part has no count, so it never shows a percentage.
import type { Id, Project, State } from '../../types';
import { agentLabel, agentsOfProject, byId, ownerDecisions, routeForRequest, sprintProgress, sprintsOf } from '../../data';

export type ItemState = 'blocked' | 'run' | 'queued' | 'found' | 'done' | 'deferred';
export type GroupId = 'needs' | 'running' | 'done' | 'left';

/** A deliverable of the import, and how far its tasks are. */
export interface SprintInput { id: Id; name: string; stage: string; phaseId: string; total: number; done: number; active: number }
/** An open request of the import project, with the page that answers it. */
export interface RequestInput { id: Id; title: string; route: string; who: string; sprint?: Id }
export interface DiscoveryInput { part: string; state: string; detail: string; route: string }
export interface LeftOutInput { title: string; why: string }
export interface ProgressInput {
  discovery: DiscoveryInput[]; sprints: SprintInput[]; requests: RequestInput[]; leftOut: LeftOutInput[]; agentsWorking: number;
}

export interface ProgressItem {
  id: string; state: ItemState; title: string;
  /** What the item measures, and how much of it is finished. Only a sprint with tasks has both. */
  done?: number; total?: number; pct?: number;
  stage?: string; detail?: string; why?: string; who?: string;
  /** The page that opens the request, or the conversation of the part. */
  route?: string; request?: boolean;
  /** The discovery part, when the item is one. */
  part?: string; discoveryState?: string;
}
export interface ProgressGroup { id: GroupId; items: ProgressItem[] }
export interface Overall { pct: number; done: number; total: number; active: number; deliverablesDone: number; deliverables: number; agents: number }
export interface ProgressModel { groups: ProgressGroup[]; overall: Overall | null }

const OK = new Set(['reported', 'reused', 'mapped', 'partial']);
const BAD = new Set(['failed', 'interrupted', 'blocked']);

export function buildProgress(input: ProgressInput): ProgressModel {
  const needs: ProgressItem[] = [], running: ProgressItem[] = [], done: ProgressItem[] = [];
  const claimed = new Set<Id>();

  for (const d of input.discovery) {
    const base = { id: 'part:' + d.part, title: d.part, part: d.part, discoveryState: d.state, detail: d.detail, route: d.route || undefined };
    if (OK.has(d.state)) done.push({ ...base, state: 'done' });
    else if (BAD.has(d.state)) needs.push({ ...base, state: 'blocked' });
    else running.push({ ...base, state: d.state === 'working' ? 'found' : 'queued' });
  }

  for (const sp of input.sprints) {
    const asks = input.requests.filter((r) => r.sprint === sp.id);
    asks.forEach((r) => claimed.add(r.id));
    const counted = sp.total > 0;
    const item: ProgressItem = {
      id: 'sprint:' + sp.id, state: 'run', title: sp.name, stage: sp.stage,
      ...(counted && { done: sp.done, total: sp.total, pct: Math.round(sp.done / sp.total * 100) }),
    };
    if (sp.phaseId === 'done') done.push({ ...item, state: 'done' });
    else if (asks.length) needs.push({ ...item, state: 'blocked', why: asks[0]!.title, route: asks[0]!.route, request: true });
    else running.push({ ...item, state: sp.phaseId === 'queued' ? 'queued' : 'run' });
  }

  for (const r of input.requests) {
    if (claimed.has(r.id)) continue;
    needs.push({ id: 'request:' + r.id, state: 'blocked', title: r.title, who: r.who, route: r.route, request: true });
  }

  const left: ProgressItem[] = input.leftOut.map((x, i) => ({ id: 'left:' + i, state: 'deferred', title: x.title, why: x.why }));
  const groups: ProgressGroup[] = ([['needs', needs], ['running', running], ['done', done], ['left', left]] as const)
    .filter(([, items]) => items.length).map(([id, items]) => ({ id, items }));

  const total = input.sprints.reduce((n, x) => n + x.total, 0);
  const tasksDone = input.sprints.reduce((n, x) => n + x.done, 0);
  const active = input.sprints.reduce((n, x) => n + x.active, 0);
  const overall: Overall | null = input.sprints.length
    ? { pct: total ? Math.round(tasksDone / total * 100) : 0, done: tasksDone, total, active, agents: input.agentsWorking,
        deliverablesDone: input.sprints.filter((x) => x.phaseId === 'done').length, deliverables: input.sprints.length }
    : null;
  return { groups, overall };
}

/** Reads the input of an import project from the website's state. A part the state does not hold comes out empty. */
export function progressInputOf(s: State, project: Project): ProgressInput {
  const requests = ownerDecisions(s, project.id).map((r): RequestInput => {
    const task = r.task ? s.tasks.find((x) => x.id === r.task) : undefined;
    const sprint = r.sprint ?? task?.sprint;
    return { id: r.id, title: r.title, route: routeForRequest(s, r), who: agentLabel(s, byId(s.agents, r.agent)), ...(sprint && { sprint }) };
  });
  const discovery = (project.importDiscovery ?? []).map((d): DiscoveryInput => ({
    part: d.part, state: d.state, detail: d.detail,
    route: d.workerId ? `/p/${project.id}/conversation/${d.workerId}` : d.part === 'architecture' ? `/r/${project.repo}/design/architecture` : '',
  }));
  const sprints = sprintsOf(s, project.id).map((sp): SprintInput => {
    const n = sprintProgress(s, sp);
    return { id: sp.id, name: sp.name, stage: sp.phase, phaseId: sp.phaseId ?? '', total: n.total, done: n.done, active: n.active };
  });
  const out = project['importLeftOut'];
  const leftOut = Array.isArray(out) ? (out as LeftOutInput[]).filter((x) => x && typeof x.title === 'string') : [];
  return { discovery, sprints, requests, leftOut, agentsWorking: agentsOfProject(s, project.id).filter((a) => a.state === 'working').length };
}
