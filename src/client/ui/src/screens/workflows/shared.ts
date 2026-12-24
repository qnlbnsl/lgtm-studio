// Routes and labels shared by the workflow list and editor.
import { t } from '../../texts';
import { ago } from '../../lib';
import type { State } from '../../types';
import * as wf from '../../server/workflows';
export type Tab = 'diagram' | 'text' | 'agents' | 'steps';
export type Edit = (change: (draft: wf.Workflow) => void) => void;
export type Select = (phase: string, block?: string) => void;
/** The page of a definition, such as `/workflows/agent/global/writer`. */
export const placePath = (ref: wf.Ref): string => '/workflows/' + (ref.kind === wf.DefinitionKind.AGENT ? 'agent' : 'flow') + '/' +
  (ref.scope === wf.DefinitionScope.SHIPPED ? 'shipped' : ref.scope === wf.DefinitionScope.GLOBAL ? 'global' : 'repo:' + encodeURIComponent(ref.repositoryId)) + '/' + encodeURIComponent(ref.id);
export const placeOfRoute = (parts: string[]): wf.Ref => {
  const at = parts[2] ?? '';
  return { kind: parts[1] === 'agent' ? wf.DefinitionKind.AGENT : wf.DefinitionKind.WORKFLOW, id: parts[3] ?? '', repositoryId: at.startsWith('repo:') ? at.slice(5) : '',
    scope: at === 'shipped' ? wf.DefinitionScope.SHIPPED : at === 'global' ? wf.DefinitionScope.GLOBAL : wf.DefinitionScope.REPOSITORY };
};
export const placeName = (ref: wf.Ref, s: State): string => ref.scope === wf.DefinitionScope.SHIPPED ? t('workflows.place.shipped') : ref.scope === wf.DefinitionScope.GLOBAL ? t('workflows.place.global') : s.repos.find((r) => r.id === ref.repositoryId)?.name ?? ref.repositoryId;
export const stateName = (state: wf.DefinitionState): string => ({ [wf.DefinitionState.PROPOSED]: t('workflows.state.proposed'), [wf.DefinitionState.APPROVED]: t('workflows.state.approved'), [wf.DefinitionState.REJECTED]: t('workflows.state.rejected'), [wf.DefinitionState.RETIRED]: t('workflows.state.retired'), [wf.DefinitionState.REVOKED]: t('workflows.state.revoked') } as Record<number, string>)[state] ?? '';
export const workName = (work: wf.AgentWork): string => ({ [wf.AgentWork.BUILD]: t('workflows.work.build'), [wf.AgentWork.TESTS]: t('workflows.work.tests'), [wf.AgentWork.REVIEW]: t('workflows.work.review'), [wf.AgentWork.EXPLORE]: t('workflows.work.explore') } as Record<number, string>)[work] ?? '';
export const folderName = (folder: wf.AgentFolder): string => ({ [wf.AgentFolder.OWN]: t('workflows.folder.own'), [wf.AgentFolder.LEAD]: t('workflows.folder.lead'), [wf.AgentFolder.LEAD_READ_ONLY]: t('workflows.folder.lead_read_only'), [wf.AgentFolder.NONE]: t('workflows.folder.none') } as Record<number, string>)[folder] ?? '';
/** The icon of a place, from what its agent does. */
export const agentIcon = (draft: wf.Workflow, id: string): string => {
  const agent = draft.agents.find((a) => a.id === id);
  if (agent && agent === draft.agents[0]) return 'crown';
  return agent?.starts.length ? 'flag' : agent?.work === wf.AgentWork.TESTS ? 'list-checks' : agent?.work === wf.AgentWork.REVIEW ? 'eye' : 'hammer';
};
export const laneName = (lane: wf.SprintLane): string => ({ [wf.SprintLane.PLANNED]: t('workflows.lane.planned'), [wf.SprintLane.IN_PROGRESS]: t('workflows.lane.progress'), [wf.SprintLane.REVIEW]: t('workflows.lane.review'), [wf.SprintLane.DONE]: t('workflows.lane.done') } as Record<number, string>)[lane] ?? '';
export const lanes = [wf.SprintLane.PLANNED, wf.SprintLane.IN_PROGRESS, wf.SprintLane.REVIEW, wf.SprintLane.DONE];
export const laneColor = (lane: wf.SprintLane): string => ({ [wf.SprintLane.PLANNED]: 'var(--color-muted)', [wf.SprintLane.IN_PROGRESS]: 'var(--color-info)', [wf.SprintLane.REVIEW]: 'var(--color-warn)', [wf.SprintLane.DONE]: 'var(--color-success)' } as Record<number, string>)[lane] ?? 'var(--color-muted)';
export const gateName = (gate: string): string => ({ end_result_agreed: t('workflows.gate.agreed'), tasks_done: t('workflows.gate.tasks'), review_closed: t('workflows.gate.review'), fix_users_cannot_see: t('workflows.gate.fix') })[gate] ?? gate;
export const gateHint = (gate: string): string => ({ end_result_agreed: t('workflows.gate.agreed_hint'), tasks_done: t('workflows.gate.tasks_hint'), review_closed: t('workflows.gate.review_hint'), fix_users_cannot_see: t('workflows.gate.fix_hint') })[gate] ?? gate;
export const gatesFor = (scope: wf.PhaseScope): readonly string[] => scope === wf.PhaseScope.PROJECT ? ['end_result_agreed'] : ['tasks_done', 'review_closed', 'fix_users_cannot_see'];
export const sideName = (draft: wf.Workflow, phaseId: string, blockId = ''): string => { const p = draft.phases.find((p) => p.id === phaseId); return (p?.name ?? phaseId) + (blockId ? ' › ' + (p?.blocks.find((b) => b.id === blockId)?.name ?? blockId) : ''); };
export const back = (draft: wf.Workflow, move: wf.WorkflowMove): boolean => draft.phases.findIndex((p) => p.id === move.toPhaseId) <= draft.phases.findIndex((p) => p.id === move.fromPhaseId);
export const bytesOf = (p: wf.WorkflowPhase): number => new TextEncoder().encode(p.steps + p.blocks.map((b) => b.steps).join('')).length;
// The contract has reason sentences, but no phase or move location fields.
// Keep a resolved location with each problem. Gate scope is checked from the
// identifiers in the draft, independently of the server's wording.
export type Problem = { reason: string; phase?: string; block?: string; move?: number };
export function workflowProblems(draft: wf.Workflow, reasons: string[]): Problem[] {
  const gates: Problem[] = draft.moves.flatMap((m, move) => {
    const phase = draft.phases.find((p) => p.id === m.fromPhaseId);
    if (!phase || !wf.GATES.includes(m.gate as typeof wf.GATES[number]) || gatesFor(phase.scope).includes(m.gate)) return [];
    return [{ phase: phase.id, ...(m.fromBlockId ? { block: m.fromBlockId } : {}), move,
      reason: t(phase.scope === wf.PhaseScope.SPRINT ? 'workflows.moves.project_gate_problem' : 'workflows.moves.sprint_gate_problem', { label: m.label, from: sideName(draft, m.fromPhaseId, m.fromBlockId), gate: gateName(m.gate) }) }];
  });
  const located = reasons.flatMap((reason): Problem[] => {
    const ordinal = /^Move\s+(\d+)\b/i.exec(reason);
    const move = ordinal ? Number(ordinal[1]) - 1 : undefined;
    if (move !== undefined) {
      // Suppress only the duplicate legacy gate sentence. The displayed gate
      // problem and its location above come from the draft, not this sentence.
      if (gates.some((p) => p.move === move) && /\bgate\b/i.test(reason)) return [];
      const m = draft.moves[move];
      if (m) return [{ reason: reason.replace(ordinal![0], t('workflows.moves.problem_source', { from: sideName(draft, m.fromPhaseId, m.fromBlockId), to: sideName(draft, m.toPhaseId, m.toBlockId), label: m.label })), phase: m.fromPhaseId, ...(m.fromBlockId ? { block: m.fromBlockId } : {}), move }];
    }
    // Exact quoted identifiers avoid matching a short identifier inside a name
    // or an unrelated word in the sentence.
    const blockId = /\bblock "([^"]+)"/i.exec(reason)?.[1];
    const phaseId = /\bphase "([^"]+)"/i.exec(reason)?.[1];
    const phase = draft.phases.find((p) => blockId ? p.blocks.some((b) => b.id === blockId) : p.id === phaseId);
    if (phase) {
      if (/\bsteps\b/i.test(reason) && bytesOf(phase) > 24576) return [{ phase: phase.id, reason: t('workflows.phase.limit_problem', { name: phase.name, count: bytesOf(phase) - 24576 }) }];
      return [{ reason, phase: phase.id, ...(blockId ? { block: blockId } : {}) }];
    }
    return [{ reason }];
  });
  return [...located, ...gates].filter((p, i, all) => all.findIndex((q) => q.reason === p.reason) === i);
}
export const problemTarget = (_draft: wf.Workflow, problem: Problem): { phase: string; block?: string; move?: number } | undefined => problem.phase ? { phase: problem.phase, ...(problem.block ? { block: problem.block } : {}), ...(problem.move !== undefined ? { move: problem.move } : {}) } : undefined;
export const problemText = (_draft: wf.Workflow, problem: Problem): string => problem.reason;

export const savedAgo = (time: number): string => Date.now() - time < 60000 ? t('workflows.list.just_now') : t('workflows.list.saved_ago', { ago: ago(time) });
