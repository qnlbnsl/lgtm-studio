// The flows and the tour of several repositories viewed together, composed from the saved flows of each one.
//
// The owner ruled on 2026-12-19 that a combined view may show flows and a tour across the chosen repositories, when the
// page assembles them at view time. This file is pure, and the same inputs always give the same flows.
//
// A flow crosses from one repository into another only where the combined view of the server links a call of the first
// to what the second answers, and that call is evidence that the scan of the first repository observed. The flow of the
// first repository must end at the file that makes that call, and the flow of the second must start at the endpoint
// that the call reaches. Two flows are never joined because their names match. Only the chosen repositories that hold a
// saved graph take part, so a repository that the person removes from the view takes its steps and its crossing flows
// with it. Nothing is stored, and no agent reads any of it.
import type { ArchitectureFlow, ArchitectureFlowStep, ArchitectureSystem, ArchitectureSystemCall, ArchitectureSystemLink } from '@lgtm/api/architecture';

/** The saved flows of one chosen repository. */
export interface RepositoryFlows { repositoryId: string; name: string; flows: readonly ArchitectureFlow[] }

/** One step of a combined flow, with the repository whose graph holds its item. */
export interface CombinedStep {
  repositoryId: string;
  /** The name of that repository, which every step shows. */
  name: string;
  step: ArchitectureFlowStep;
  /** The flow of that repository's own graph that holds the step, and the position of the step in it, from zero. */
  flowId: string;
  index: number;
  /** True for the first step in another repository: the endpoint that the call of the step before reaches. */
  crossing: boolean;
}

/** A flow of the combined view: one flow of a repository, continued by one flow of another across a linked call. */
export interface CombinedFlow {
  /** `from/flow>to/flow`, which names both repositories, so that a choice of repositories can drop it at once. */
  id: string;
  title: string;
  steps: CombinedStep[];
  /** The repositories of the flow, in order. */
  repositoryIds: [string, string];
  /** The call where the flow crosses: its place in the first repository, and the endpoint in the second. */
  call: ArchitectureSystemCall;
}

/** One group of the list of flows: the flows of one repository, or the flows that cross between repositories. */
export interface FlowGroup {
  /** The repository, or empty for the group of crossing flows. */
  repositoryId: string;
  name: string;
  flows: { id: string; title: string }[];
}

/** The identifier of a combined flow. */
export const combinedFlowId = (fromRepositoryId: string, fromFlow: string, toRepositoryId: string, toFlow: string): string =>
  `${fromRepositoryId}/${fromFlow}>${toRepositoryId}/${toFlow}`;

/** The repositories that a combined flow names, from its identifier. */
export function flowRepositories(id: string): string[] {
  const at = id.indexOf('>');
  if (at < 0) return [];
  const repo = (half: string) => half.slice(0, half.indexOf('/'));
  return [repo(id.slice(0, at)), repo(id.slice(at + 1))].filter(Boolean);
}

/** True when a step is in the file that makes a call, as an item of that file or with that file as its evidence. */
function sends(step: ArchitectureFlowStep, call: ArchitectureSystemCall): boolean {
  if (!call.path) return false;
  return step.itemId === 'f:' + call.path || step.itemId.startsWith('s:' + call.path + '#') || step.evidence.some((one) => one.path === call.path);
}

/**
 * The flows that cross between the chosen repositories. For each call of each link of the server, a flow of the calling
 * repository whose last step makes the call is continued by each flow of the answering repository whose first step is
 * the endpoint that the call reaches. The order follows the links, then their calls, then the flows of each graph.
 */
export function crossingFlows(system: ArchitectureSystem, saved: readonly RepositoryFlows[]): CombinedFlow[] {
  const of = new Map(saved.map((one) => [one.repositoryId, one]));
  const shown = new Set(system.parts.filter((part) => !part.missing && part.board).map((part) => part.repositoryId));
  const out: CombinedFlow[] = [];
  const seen = new Set<string>();
  const add = (link: ArchitectureSystemLink, call: ArchitectureSystemCall, first: RepositoryFlows, last: RepositoryFlows, from: ArchitectureFlow, to: ArchitectureFlow) => {
    const id = combinedFlowId(first.repositoryId, from.id, last.repositoryId, to.id);
    if (seen.has(id)) return;
    seen.add(id);
    out.push({
      id, title: `${from.title} → ${to.title}`, repositoryIds: [link.fromRepositoryId, link.toRepositoryId], call,
      steps: [
        ...from.steps.map((step, index) => ({ repositoryId: first.repositoryId, name: first.name, step, flowId: from.id, index, crossing: false })),
        ...to.steps.map((step, index) => ({ repositoryId: last.repositoryId, name: last.name, step, flowId: to.id, index, crossing: index === 0 })),
      ],
    });
  };
  for (const link of system.links) {
    const first = of.get(link.fromRepositoryId), last = of.get(link.toRepositoryId);
    if (!first || !last || !shown.has(first.repositoryId) || !shown.has(last.repositoryId)) continue;
    for (const call of link.calls) {
      if (!call.endpoint) continue;
      for (const from of first.flows) {
        const end = from.steps.at(-1);
        if (!end || !sends(end, call)) continue;
        for (const to of last.flows) if (to.steps[0]?.itemId === call.endpoint) add(link, call, first, last, from, to);
      }
    }
  }
  return out;
}

/** The list of flows, grouped: the flows of each chosen repository in its order, then the flows that cross between them. */
export function flowGroups(saved: readonly RepositoryFlows[], crossing: readonly CombinedFlow[], crossingName: string): FlowGroup[] {
  const groups: FlowGroup[] = saved.filter((one) => one.flows.length).map((one) => ({
    repositoryId: one.repositoryId, name: one.name, flows: one.flows.map((flow) => ({ id: flow.id, title: flow.title })),
  }));
  if (crossing.length) groups.push({ repositoryId: '', name: crossingName, flows: crossing.map((flow) => ({ id: flow.id, title: flow.title })) });
  return groups;
}

/** A place in the combined tour: a crossing flow and one of its steps. */
export interface TourPlace { flow: number; step: number }

/** The place of the tour that an address names, or null when the flow is not among the crossing flows. */
export function tourPlace(crossing: readonly CombinedFlow[], flowId: string, step: number): TourPlace | null {
  const flow = crossing.findIndex((one) => one.id === flowId);
  if (flow < 0) return null;
  return { flow, step: Math.min(Math.max(0, step), crossing[flow]!.steps.length - 1) };
}

/** The next or the previous place of the tour. The tour runs through each crossing flow in turn, and ends after the last step of the last. */
export function tourStep(crossing: readonly CombinedFlow[], at: TourPlace, by: 1 | -1): TourPlace | null {
  const steps = crossing[at.flow]?.steps.length ?? 0;
  const step = at.step + by;
  if (step >= 0 && step < steps) return { flow: at.flow, step };
  const flow = at.flow + by;
  if (flow < 0 || flow >= crossing.length) return null;
  return { flow, step: by > 0 ? 0 : crossing[flow]!.steps.length - 1 };
}
