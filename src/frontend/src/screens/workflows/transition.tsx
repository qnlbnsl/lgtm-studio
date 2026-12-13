import { useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { Dialog } from '../../ui';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { gateHint, gateName, gatesFor, sideName, type Edit, type Problem } from './shared';

export type Rule = 'who' | 'check';
export function PhaseOptions({ draft }: { draft: wf.Workflow }) {
  return <>{draft.phases.map((p) => <optgroup key={p.id} label={p.name}><option value={p.id + '|'}>{p.name}</option>{p.blocks.map((b) => <option key={b.id} value={p.id + '|' + b.id}>{sideName(draft, p.id, b.id)}</option>)}</optgroup>)}</>;
}
export function TransitionDetail({ draft, index, edit, readOnly, problems, rule, remove }: { draft: wf.Workflow; index: number; edit: Edit; readOnly: boolean; problems: Problem[]; rule: (type: Rule) => void; remove: () => void }) {
  const move = draft.moves[index]!;
  const path = (side: 'from' | 'to', value: string) => {
    const [phase = '', block = ''] = value.split('|');
    edit((d) => { const m = d.moves[index]!; if (side === 'from') { m.fromPhaseId = phase; m.fromBlockId = block; } else { m.toPhaseId = phase; m.toBlockId = block; } });
  };
  return <div class="wfb-detail wfb-transition-detail">
    <label class="field"><span>{t('workflows.moves.label')}</span><input class="input" value={move.label} readOnly={readOnly} onInput={(e) => { const label = e.currentTarget.value; edit((d) => { d.moves[index]!.label = label; }); }} /></label>
    {problems.filter((p) => p.move === index).map((p) => <p key={p.reason} class="wfb-detail-problem wfb-warn"><Icon name="triangle-alert" size={14} />{p.reason}</p>)}
    <section class="wfb-section"><h3>{t('workflows.moves.path')}</h3>{(['from', 'to'] as const).map((side) => <label key={side} class="field"><span>{t(side === 'from' ? 'workflows.moves.from' : 'workflows.moves.to')}</span><select class="input" disabled={readOnly} value={side === 'from' ? move.fromPhaseId + '|' + move.fromBlockId : move.toPhaseId + '|' + move.toBlockId} onChange={(e) => path(side, e.currentTarget.value)}><PhaseOptions draft={draft} /></select></label>)}</section>
    <section class="wfb-section"><h3>{t('workflows.rule.rules')}</h3>
      <div class="wfb-rule-row"><Icon name="bot" size={16} /><div><b>{t('workflows.moves.by')}</b><p>{move.by === wf.MoveActor.OWNER ? t('workflows.moves.owner') : t('workflows.moves.lead')}</p></div>{!readOnly && <button type="button" class="btn icon" aria-label={t('workflows.rule.edit_who')} title={t('workflows.rule.edit_who')} onClick={() => rule('who')}><Icon name="pencil" size={14} /></button>}</div>
      <div class="wfb-rule-row"><Icon name="lock" size={16} /><div><b>{t('workflows.moves.gate')}</b><p>{move.gate ? gateName(move.gate) : t('workflows.moves.no_gate')}</p>{move.gate && <small>{gateHint(move.gate)}</small>}</div>{!readOnly && <button type="button" class="btn icon" aria-label={t('workflows.rule.edit_check')} title={t('workflows.rule.edit_check')} onClick={() => rule('check')}><Icon name={move.gate ? 'pencil' : 'plus'} size={14} /></button>}</div>
    </section>
    {!readOnly && <button type="button" class="btn danger wfb-delete" onClick={remove}>{t('workflows.moves.delete')}</button>}
  </div>;
}
export function RuleDialog({ draft, index, initial, edit, close }: { draft: wf.Workflow; index: number; initial?: Rule | undefined; edit: Edit; close: () => void }) {
  const move = draft.moves[index]!;
  const [type, setType] = useState<Rule | undefined>(initial);
  const [by, setBy] = useState(move.by), [gate, setGate] = useState(move.gate);
  const phase = draft.phases.find((p) => p.id === move.fromPhaseId)!;
  return <Dialog title={t('workflows.rule.add')} onClose={close} foot={<>{type && <button type="button" class="btn" onClick={() => setType(undefined)}>{t('workflows.rule.back')}</button>}<span class="grow" /><button type="button" class="btn" onClick={close}>{t('workflows.common.cancel')}</button>{type && <button type="button" class="btn primary" onClick={() => { edit((d) => { if (type === 'who') d.moves[index]!.by = by; else d.moves[index]!.gate = gate; }); close(); }}>{t('workflows.rule.apply')}</button>}</>}>
    <p class="wfb-rule-context">{move.label} <span class="muted">· {sideName(draft, move.fromPhaseId, move.fromBlockId)} → {sideName(draft, move.toPhaseId, move.toBlockId)}</span></p>
    {!type ? <div class="wfb-rule-types">{(['who', 'check'] as const).map((kind) => <button key={kind} type="button" onClick={() => setType(kind)}><Icon name={kind === 'who' ? 'user' : 'lock'} size={18} /><span><b>{t(kind === 'who' ? 'workflows.moves.by' : 'workflows.moves.gate')}</b><small>{t(kind === 'who' ? 'workflows.rule.who_hint' : 'workflows.rule.check_hint')}</small></span><Icon name="chevron-right" size={14} /></button>)}</div> : type === 'who' ? <label class="field"><span>{t('workflows.moves.by')}</span><select autofocus class="input" aria-label={t('workflows.moves.by')} value={by} onChange={(e) => setBy(Number(e.currentTarget.value))}><option value={wf.MoveActor.LEAD}>{t('workflows.moves.lead')}</option><option value={wf.MoveActor.OWNER}>{t('workflows.moves.owner')}</option></select><small>{t('workflows.rule.who_hint')}</small></label> : <label class="field"><span>{t('workflows.moves.gate')}</span><select autofocus class="input" aria-label={t('workflows.moves.gate')} value={gate} onChange={(e) => setGate(e.currentTarget.value)}><option value="">{t('workflows.moves.no_gate')}</option>{gate && !gatesFor(phase.scope).includes(gate) && <option value={gate}>{gateName(gate)}</option>}{gatesFor(phase.scope).map((g) => <option key={g} value={g}>{gateName(g)}</option>)}</select><small>{gate ? gateHint(gate) : t('workflows.rule.check_hint')}</small></label>}
  </Dialog>;
}
