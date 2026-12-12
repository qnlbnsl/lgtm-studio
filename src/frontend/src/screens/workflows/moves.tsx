import { useEffect, useRef, useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { Menu } from '../../ui';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { back, gateHint, gateName, gatesFor, sideName, type Problem, type Edit, type Select } from './shared';

function MoveFields({ draft, phase, initial, commit, cancel }: { draft: wf.Workflow; phase: wf.WorkflowPhase; initial?: wf.WorkflowMove; commit: (move: wf.WorkflowMove) => void; cancel?: () => void }) {
  const form = useRef<HTMLDivElement>(null);
  useEffect(() => { if (initial) form.current?.querySelector('select')?.focus(); }, []);
  const [to, setTo] = useState(initial ? initial.toPhaseId + '|' + initial.toBlockId : '');
  const [label, setLabel] = useState(initial?.label ?? ''), [gate, setGate] = useState(initial?.gate ?? '');
  const [by, setBy] = useState(initial?.by ?? wf.MoveActor.LEAD);
  const submit = () => {
    if (!to || !label.trim()) return;
    const [target = '', block = ''] = to.split('|');
    commit(wf.newMove({ phase: phase.id, block: initial?.fromBlockId ?? '' }, { phase: target, block }, label.trim(), by, gate));
    if (!initial) { setTo(''); setLabel(''); setGate(''); setBy(wf.MoveActor.LEAD); }
  };
  return <div ref={form} class="wfb-move-fields" role="group" aria-label={initial ? t('workflows.moves.edit') : t('workflows.moves.add')} onKeyDown={(e) => { if (e.key === 'Enter' && !(e.target instanceof HTMLSelectElement)) { e.preventDefault(); submit(); } else if (e.key === 'Escape') { e.preventDefault(); cancel?.(); } }}>
    {initial && <p class="wfb-editing">{t('workflows.moves.editing', { label: initial.label, to: sideName(draft, initial.toPhaseId, initial.toBlockId) })}</p>}
    <label><span>{t('workflows.moves.to')}</span><select class="input" aria-label={t('workflows.moves.to')} value={to} onChange={(e) => setTo(e.currentTarget.value)}><option value="">{t('workflows.moves.choose')}</option>{draft.phases.map((p) => <optgroup label={p.name} key={p.id}><option value={p.id + '|'}>{p.name}</option>{p.blocks.map((b) => <option value={p.id + '|' + b.id} key={b.id}>{sideName(draft, p.id, b.id)}</option>)}</optgroup>)}</select></label>
    <label><span>{t('workflows.moves.label')}</span><input class="input" aria-label={t('workflows.moves.label')} value={label} onInput={(e) => setLabel(e.currentTarget.value)} /></label>
    <label><span>{t('workflows.moves.by')}</span><select class="input" aria-label={t('workflows.moves.by')} value={by} onChange={(e) => setBy(Number(e.currentTarget.value))}><option value={wf.MoveActor.LEAD}>{t('workflows.moves.lead')}</option><option value={wf.MoveActor.OWNER}>{t('workflows.moves.owner')}</option></select></label>
    <label><span>{t('workflows.moves.gate')}</span><select class="input" aria-label={t('workflows.moves.gate')} value={gate} onChange={(e) => setGate(e.currentTarget.value)}><option value="">{t('workflows.moves.no_gate')}</option>{!gatesFor(phase.scope).includes(gate) && gate && <option value={gate}>{gateName(gate)}</option>}{gatesFor(phase.scope).map((g) => <option value={g} key={g}>{gateName(g)}</option>)}</select></label>
    <div class="wfb-inline-actions"><button class="btn primary" type="button" disabled={!to || !label.trim()} onClick={submit}>{initial ? t('workflows.moves.apply') : t('workflows.moves.add')}</button>{cancel && <button class="btn" type="button" onClick={cancel}>{t('workflows.common.cancel')}</button>}</div>
  </div>;
}

export function Moves({ draft, phase, block, edit, select, readOnly, problems }: { problems: Problem[]; draft: wf.Workflow; phase: wf.WorkflowPhase; block?: wf.WorkflowBlock | undefined; edit: Edit; select: Select; readOnly: boolean }) {
  const [editing, setEditing] = useState<number | null>(null), [focus, setFocus] = useState<number | null>(null);
  const host = useRef<HTMLElement>(null);
  const outgoing = draft.moves.map((m, i) => ({ m, i })).filter(({ m }) => m.fromPhaseId === phase.id && (!block || m.fromBlockId === block.id));
  const incoming = draft.moves.filter((m) => m.toPhaseId === phase.id && (!block || m.toBlockId === block.id));
  useEffect(() => { if (editing !== null) host.current?.querySelector('table')?.scrollIntoView({ block: 'start' }); }, [editing]);
  useEffect(() => { if (focus !== null) host.current?.querySelector<HTMLButtonElement>(`[data-move="${focus}"]`)?.focus(); }, [focus]);
  return <>
    <section class="wfb-section wfb-moves-section" ref={host}><h3 tabindex={-1}>{t('workflows.phase.moves')}</h3>
      {!outgoing.length && <p class={phase.lane === wf.SprintLane.DONE ? 'muted' : 'wfb-warn'}>{phase.lane === wf.SprintLane.DONE ? t('workflows.moves.ends') : t('workflows.moves.no_way')}</p>}
      {outgoing.length > 0 && <table class="table wfb-moves" aria-label={t('workflows.phase.moves')}><thead><tr>{[t('workflows.moves.to'), t('workflows.moves.label'), t('workflows.moves.by'), t('workflows.moves.gate')].map((h) => <th key={h}>{h}</th>)}{!readOnly && <th aria-label={t('workflows.common.actions')} />}</tr></thead><tbody>
        {outgoing.map(({ m, i }) => { const issues = problems.filter((p) => p.move === i); return editing === i ? <tr key={i} data-editing="true"><td colSpan={readOnly ? 4 : 5}><MoveFields draft={draft} phase={phase} initial={m} cancel={() => { setEditing(null); setFocus(i); }} commit={(move) => { edit((d) => { d.moves[i] = move; }); setEditing(null); setFocus(i); }} /></td></tr> : <tr key={i} data-problem={issues.length ? 'true' : undefined}><td data-label={t('workflows.moves.to')}>
          {m.fromBlockId && !block && <small class="muted">{t('workflows.moves.from_block', { name: phase.blocks.find((b) => b.id === m.fromBlockId)?.name ?? m.fromBlockId })}</small>}
          <button class="link wfb-target" type="button" data-move={i} onClick={() => select(m.toPhaseId, m.toBlockId)}><span aria-label={back(draft, m) ? t('workflows.moves.back') : t('workflows.moves.forward')}>{back(draft, m) ? '↶' : '→'}</span>{sideName(draft, m.toPhaseId, m.toBlockId)}</button></td>
          <td data-label={t('workflows.moves.label')}>{m.label}{issues.map((p) => <p class="wfb-move-problem wfb-error" key={p.reason}><Icon name="triangle-alert" size={14} />{p.reason}</p>)}</td><td data-label={t('workflows.moves.by')}><span class={m.by === wf.MoveActor.OWNER ? 'wfb-health wfb-warn' : 'wfb-health'}>{m.by === wf.MoveActor.OWNER && <Icon name="user" size={13} />}{m.by === wf.MoveActor.OWNER ? t('workflows.moves.owner') : t('workflows.moves.lead')}</span></td><td data-label={t('workflows.moves.gate')}><span class="wfb-health" title={gateHint(m.gate)}>{m.gate && <Icon name="lock" size={13} />}{m.gate ? gateName(m.gate) : '—'}</span></td>
          {!readOnly && <td><Menu class="btn icon" label={t('workflows.moves.actions')} align="end" trigger={<Icon name="ellipsis" size={14} />} items={[{ label: t('workflows.moves.edit'), onSelect: () => { setFocus(null); setEditing(i); } }, { label: t('workflows.moves.delete'), danger: true, onSelect: () => edit((d) => { d.moves.splice(i, 1); }) }]} /></td>}</tr>; })}
      </tbody></table>}
      {!readOnly && editing === null && <MoveFields key={phase.id + ':' + (block?.id ?? '')} draft={draft} phase={phase} commit={(move) => { move.fromBlockId = block?.id ?? ''; edit((d) => { d.moves.push(move); }); setFocus(draft.moves.length); }} />}
    </section>
    <section class="wfb-section"><h3>{t('workflows.phase.arrives')}</h3><div class="wfb-arrivals">{incoming.length ? incoming.map((m, i) => <button class="link" type="button" key={i} onClick={() => select(m.fromPhaseId, m.fromBlockId)}>{sideName(draft, m.fromPhaseId, m.fromBlockId)} <span class="muted">({m.label})</span></button>) : <span class={!phase.first ? 'wfb-warn' : 'muted'}>{t('workflows.moves.no_arrivals')}</span>}</div></section>
  </>;
}
