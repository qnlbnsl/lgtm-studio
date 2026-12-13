import * as wf from '../../server/workflows';
import { t } from '../../texts';
import { roleName } from './shared';

export type PickerAnchor = { left: number; right: number; top: number; bottom: number };
export type NextStepRequest = {
  source: string; scope: wf.PhaseScope; anchor: PickerAnchor; trigger: HTMLElement;
  insert?: number; toolbar?: boolean; ghost?: { x: number; y: number }; rules?: number;
};
export type NextStepChoice = { id: string; name: string; description: string; group: 'suggested' | 'workers' | 'existing' | 'blank'; phase?: wf.WorkflowPhase; role?: wf.AgentRole; existing?: string };
const phaseWords = (name: string) => name.replace(/^\d+\s+/, '');
const words = (name: string) => phaseWords(name).trim().toLocaleLowerCase();
const aliases: Record<string, string> = { 'design and teams': 'design', 'keep running': 'running' };
export const phaseKind = (phase: wf.WorkflowPhase) => aliases[words(phase.name)] ?? words(phase.name);
const phaseKeys = { define: 'define', design: 'design', running: 'running', plan: 'plan', build: 'build', verify: 'verify', review: 'review', 'hand over': 'handover', done: 'done' } as const;
export const templateName = (phase: wf.WorkflowPhase) => {
  const kind = phaseKind(phase) as keyof typeof phaseKeys;
  return kind in phaseKeys ? t(`workflows.next.phase_${phaseKeys[kind]}`) : phaseWords(phase.name);
};
export const phaseDescription = (phase: wf.WorkflowPhase) => {
  const kind = phaseKind(phase) as keyof typeof phaseKeys;
  return kind in phaseKeys ? t(`workflows.next.about_${kind === 'hand over' ? 'hand_over' : phaseKeys[kind]}`) : t('workflows.next.existing_hint');
};
const workerHints = { [wf.AgentRole.BUILDER]: 'workflows.next.role_2', [wf.AgentRole.TEST_WRITER]: 'workflows.next.role_3', [wf.AgentRole.REVIEWER]: 'workflows.next.role_4', [wf.AgentRole.TEAM_LEAD]: 'workflows.next.role_5' } as const;
export function nextStepChoices(draft: wf.Workflow, templates: wf.Workflow | null, request: NextStepRequest, query: string): NextStepChoice[] {
  const source = draft.phases.find((p) => p.id === request.source);
  const template = templates?.phases.find((p) => source && phaseKind(p) === phaseKind(source));
  const suggested: NextStepChoice[] = [];
  if (templates) {
    const peers = templates.phases.filter((p) => p.scope === request.scope);
    const at = template ? peers.indexOf(template) : -1;
    const following = at < 0 ? peers : peers.slice(at + 1);
    const backs = template ? templates.moves.filter((m) => m.fromPhaseId === template.id && peers.findIndex((p) => p.id === m.toPhaseId) < at).map((m) => peers.find((p) => p.id === m.toPhaseId)!).filter(Boolean) : [];
    for (const p of [...following, ...backs]) {
      const existing = draft.phases.find((q) => phaseKind(p) === phaseKind(q));
      const backward = backs.includes(p);
      if (p.scope !== request.scope || (existing && (!backward || existing.id === source?.id)) || suggested.some((c) => c.phase?.id === p.id)) continue;
      suggested.push({ id: 'template-' + p.id, group: 'suggested', name: templateName(p), description: phaseDescription(p), phase: p, ...(existing ? { existing: existing.id } : {}) });
      if (suggested.length === 3) break;
    }
  }
  const workers: NextStepChoice[] = source && request.insert === undefined && !request.toolbar ? [wf.AgentRole.BUILDER, wf.AgentRole.TEST_WRITER, wf.AgentRole.REVIEWER, wf.AgentRole.TEAM_LEAD].map((role) => ({ id: 'worker-' + role, group: 'workers', role, name: roleName(role), description: t(workerHints[role as keyof typeof workerHints]) })) : [];
  const existing: NextStepChoice[] = draft.phases.filter((p) => p.id !== source?.id && p.id !== (request.insert === undefined ? undefined : draft.moves[request.insert]?.toPhaseId)).map((p) => ({ id: 'existing-' + p.id, group: 'existing', name: p.name, description: phaseDescription(p), phase: p, existing: p.id }));
  const blank: NextStepChoice = { id: 'blank', group: 'blank', name: t('workflows.next.blank'), description: t('workflows.next.blank_hint') };
  const matches = (c: NextStepChoice) => (c.name + ' ' + c.description).toLocaleLowerCase().includes(query.trim().toLocaleLowerCase());
  return [...suggested.filter(matches), ...workers.filter(matches), ...(query.trim() ? existing.filter(matches) : existing.slice(0, 5)), ...[blank].filter(matches)];
}

// A picker action always changes a copy in one operation. The editor owns its undo snapshot.
export function applyNextStep(draft: wf.Workflow, templates: wf.Workflow | null, request: NextStepRequest, choice: NextStepChoice): { next: wf.Workflow; phase: string; block?: string; transition?: number; message: string; blank?: boolean } {
  const next = wf.copyWorkflow(draft), source = next.phases.find((p) => p.id === request.source);
  if (choice.role !== undefined && source) {
    const block = wf.newBlock(next, choice.name); block.role = choice.role; source.blocks.push(block);
    return { next, phase: source.id, block: block.id, message: t('workflows.next.added_worker', { name: choice.name, source: phaseWords(source.name) }) };
  }
  let phase = next.phases.find((p) => p.id === choice.existing);
  const existing = !!phase;
  if (!phase) {
    phase = wf.newPhase(next, source, choice.phase ? choice.name : t('workflows.phase.new'), '');
    phase.scope = request.scope; phase.first = !next.phases.some((p) => p.scope === request.scope); phase.blocks = [];
    if (choice.phase && templates) {
      const copy = wf.copyWorkflow(templates).phases.find((p) => p.id === choice.phase!.id)!;
      phase.lane = copy.lane; phase.steps = copy.steps;
      const taken = wf.identifiers(next); taken.add(phase.id);
      phase.blocks = copy.blocks.map((b) => { b.id = wf.newId('block', taken); taken.add(b.id); return b; });
    }
    next.phases.splice(source ? next.phases.indexOf(source) + 1 : next.phases.length, 0, phase);
  }
  const defaultMove = (from: wf.WorkflowPhase, to: wf.WorkflowPhase) => wf.newMove({ phase: from.id, block: '' }, { phase: to.id, block: '' }, t('workflows.next.done_label', { name: phaseWords(from.name) }), wf.MoveActor.LEAD, '');
  let move: wf.WorkflowMove | undefined;
  if (request.insert !== undefined) {
    const old = next.moves[request.insert]!;
    // Retain the selected transition's source block and all its rules.
    move = { ...old, toPhaseId: phase.id, toBlockId: '' };
    const target = next.phases.find((p) => p.id === old.toPhaseId)!;
    const onward = defaultMove(phase, target); onward.toBlockId = old.toBlockId;
    next.moves.splice(request.insert, 1); next.moves.push(move, onward);
  } else if (source) {
    move = defaultMove(source, phase);
    const from = templates?.phases.find((p) => phaseKind(p) === phaseKind(source));
    const to = templates?.phases.find((p) => phaseKind(p) === phaseKind(phase));
    const templateMove = templates?.moves.find((m) => m.fromPhaseId === from?.id && m.toPhaseId === to?.id);
    if (templateMove && choice.group === 'suggested') { move.label = templateMove.label; move.by = templateMove.by; move.gate = templateMove.gate; }
    next.moves.push(move);
  }
  const message = source && move ? t(existing ? 'workflows.next.connected' : 'workflows.next.added', { name: phaseWords(phase.name), source: phaseWords(source.name), actor: move.by === wf.MoveActor.OWNER ? t('workflows.moves.owner').toLocaleLowerCase() : t('workflows.moves.lead').toLocaleLowerCase(), label: move.label }) : t('workflows.next.added_first', { name: phaseWords(phase.name) });
  return { next, phase: phase.id, ...(existing && move ? { transition: next.moves.indexOf(move) } : {}), message, blank: !choice.phase && !existing };
}
