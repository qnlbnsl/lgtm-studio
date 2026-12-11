// Routes and labels shared by the workflow list and editor.
import { t } from '../../texts';
import { ago } from '../../lib';
import type { State } from '../../types';
import * as wf from '../../server/workflows';
export type Tab = 'phases' | 'map' | 'settings' | 'history';
export type Edit = (change: (draft: wf.Workflow) => void) => void;
export type Select = (phase: string, block?: string) => void;
export const placeOf = (entry: wf.WorkflowEntry, folder?: string): wf.WorkflowPlace => ({ scope: entry.scope, ...(entry.repositoryId ? { repositoryId: entry.repositoryId } : {}), ...(entry.scope === wf.WorkflowScope.SERVICE && folder !== undefined ? { folder } : {}) });
export const placePath = (place: wf.WorkflowPlace): string => '/workflows/' + (place.scope === wf.WorkflowScope.SHIPPED ? 'default' : place.scope === wf.WorkflowScope.SERVICE ? 'server' : 'repo/' + encodeURIComponent(place.repositoryId ?? ''));
export const placeName = (place: wf.WorkflowPlace, s: State): string => place.scope === wf.WorkflowScope.SHIPPED ? t('workflows.place.shipped') : place.scope === wf.WorkflowScope.SERVICE ? t('workflows.place.server') : s.repos.find((r) => r.id === place.repositoryId)?.name ?? place.repositoryId ?? '';
export const laneName = (lane: wf.SprintLane): string => ({ [wf.SprintLane.PLANNED]: t('workflows.lane.planned'), [wf.SprintLane.IN_PROGRESS]: t('workflows.lane.progress'), [wf.SprintLane.REVIEW]: t('workflows.lane.review'), [wf.SprintLane.DONE]: t('workflows.lane.done') } as Record<number, string>)[lane] ?? '';
export const lanes = [wf.SprintLane.PLANNED, wf.SprintLane.IN_PROGRESS, wf.SprintLane.REVIEW, wf.SprintLane.DONE];
export const roleName = (role: wf.AgentRole): string => ({ [wf.AgentRole.PROJECT_LEAD]: t('workflows.role.project'), [wf.AgentRole.TEAM_LEAD]: t('workflows.role.team'), [wf.AgentRole.BUILDER]: t('workflows.role.builder'), [wf.AgentRole.TEST_WRITER]: t('workflows.role.tests'), [wf.AgentRole.REVIEWER]: t('workflows.role.reviewer') } as Record<number, string>)[role] ?? '';
export const roleIcon = (role: wf.AgentRole): string => ({ [wf.AgentRole.PROJECT_LEAD]: 'crown', [wf.AgentRole.TEAM_LEAD]: 'flag', [wf.AgentRole.BUILDER]: 'hammer', [wf.AgentRole.TEST_WRITER]: 'list-checks', [wf.AgentRole.REVIEWER]: 'eye' } as Record<number, string>)[role] ?? 'flag';
export const gateName = (gate: string): string => ({ end_result_agreed: t('workflows.gate.agreed'), tasks_done: t('workflows.gate.tasks'), review_closed: t('workflows.gate.review'), fix_users_cannot_see: t('workflows.gate.fix') })[gate] ?? gate;
export const gateHint = (gate: string): string => ({ end_result_agreed: t('workflows.gate.agreed_hint'), tasks_done: t('workflows.gate.tasks_hint'), review_closed: t('workflows.gate.review_hint'), fix_users_cannot_see: t('workflows.gate.fix_hint') })[gate] ?? gate;
export const gatesFor = (scope: wf.PhaseScope): readonly string[] => scope === wf.PhaseScope.PROJECT ? ['end_result_agreed'] : ['tasks_done', 'review_closed', 'fix_users_cannot_see'];
export const sideName = (draft: wf.Workflow, phaseId: string, blockId = ''): string => { const p = draft.phases.find((p) => p.id === phaseId); return (p?.name ?? phaseId) + (blockId ? ' › ' + (p?.blocks.find((b) => b.id === blockId)?.name ?? blockId) : ''); };
export const back = (draft: wf.Workflow, move: wf.WorkflowMove): boolean => draft.phases.findIndex((p) => p.id === move.toPhaseId) <= draft.phases.findIndex((p) => p.id === move.fromPhaseId);
export const bytesOf = (p: wf.WorkflowPhase): number => new TextEncoder().encode(p.steps + p.blocks.map((b) => b.steps).join('')).length;
export function problemTarget(draft: wf.Workflow, problem: string): { phase: string; block?: string } | undefined {
  // A move's number identifies its source even when a missing target has no row.
  const move = /\bmove\s+(\d+)/i.exec(problem);
  if (move) { const m = draft.moves[Number(move[1]) - 1]; if (m) return { phase: m.fromPhaseId, block: m.fromBlockId || undefined }; }
  for (const p of draft.phases) {
    for (const b of p.blocks) if ((b.id && problem.includes(b.id)) || (b.name && problem.includes(b.name))) return { phase: p.id, block: b.id };
    if ((p.id && problem.includes(p.id)) || (p.name && problem.includes(p.name))) return { phase: p.id };
  }
  return undefined;
}

export function problemText(draft: wf.Workflow, problem: string): string {
  const match = /\bmove\s+(\d+)/i.exec(problem);
  const move = match ? draft.moves[Number(match[1]) - 1] : undefined;
  return move ? problem.replace(match![0], t('workflows.moves.problem_source', { from: sideName(draft, move.fromPhaseId, move.fromBlockId), to: sideName(draft, move.toPhaseId, move.toBlockId), label: move.label })) : problem;
}

export const savedAgo = (time: number): string => Date.now() - time < 60000 ? t('workflows.list.just_now') : t('workflows.list.saved_ago', { ago: ago(time) });
