import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { confirm } from '../../actions';
import { Empty, Menu } from '../../ui';
import { CodeEditor } from '../../editor';
import { Switch } from '../service';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { bytesOf, gateName, gatesFor, laneName, lanes, type Problem, problemTarget, problemText, agentIcon, type Edit, type Select } from './shared';
import { Moves } from './moves';
import { AgentSelect, Requirements } from './agents';

// Interpret the message only for display. Editing always uses the original document.
function StepList({ text }: { text: string }) {
  return <ol class="wfb-step-list" aria-label={t('workflows.phase.instructions')}>{text.split(/\r?\n/).filter((line) => line.trim()).map((line, i) => {
    const step = /^\s*(.+?)\s*->\s*([^:]+?)(?:\s*:\s*(.*))?\s*$/.exec(line);
    if (!step) return <li key={i}><span>{line}</span></li>;
    const [, when, next, action] = step;
    const question = when!.trim().endsWith('?') || next!.trim().endsWith('?');
    return <li key={i}><span class="wfb-step-path">{question && <span class="wfb-step-question" role="img" aria-label={t('workflows.phase.question')}>?</span>}{when!.trim()} → {next!.trim()}</span>{action && <span class="muted">{action}</span>}</li>;
  })}</ol>;
}

export function PhaseDetail({ draft, phase, block, edit, select, selectTransition, problems, readOnly, save, reorder, backToList, focusName, focusSteps }: { draft: wf.Workflow; phase: wf.WorkflowPhase | undefined; block?: wf.WorkflowBlock | undefined; edit: Edit; select: Select; selectTransition: (index: number) => void; problems: Problem[]; readOnly: boolean; save: () => void; reorder: (id: string, delta: number) => void; backToList: () => void; focusName: string; focusSteps: string }) {
  const [editing, setEditing] = useState(false);
  useEffect(() => setEditing(false), [phase?.id, block?.id]);
  const name = useRef<HTMLTextAreaElement>(null);
  const pane = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => { if (pane.current) pane.current.scrollTop = 0; }, [phase?.id, block?.id]);
  useEffect(() => { if (focusName && focusName === (block?.id ?? phase?.id)) { name.current?.focus(); name.current?.select(); } }, [focusName, phase?.id, block?.id]);
  useEffect(() => { if (focusSteps && focusSteps === block?.id) setEditing(true); }, [focusSteps, block?.id]);
  // Two frames: a closing phone sheet hands focus back to its trigger first, so the steps take it after that.
  useLayoutEffect(() => { if (editing && focusSteps === block?.id) { let frame = requestAnimationFrame(() => { frame = requestAnimationFrame(() => pane.current?.querySelector<HTMLElement>('.cm-content')?.focus()); }); return () => cancelAnimationFrame(frame); } }, [editing, focusSteps, block?.id]);
  if (!phase) return <div class="wfb-detail"><Empty title={t('workflows.phase.none')} /></div>;
  const index = draft.phases.indexOf(phase), bytes = bytesOf(phase);
  const inPhase = (d: wf.Workflow) => d.phases.find((p) => p.id === phase.id)!;
  const inBlock = (d: wf.Workflow) => inPhase(d).blocks.find((b) => b.id === block!.id)!;
  const changeScope = (scope: wf.PhaseScope) => {
    const cleared = draft.moves.filter((m) => m.fromPhaseId === phase.id && m.gate && !gatesFor(scope).includes(m.gate));
    const change = () => edit((d) => { const p = inPhase(d); p.scope = scope; if (p.first) d.phases.filter((x) => x.id !== p.id && x.scope === scope).forEach((x) => { x.first = false; }); for (const m of d.moves) if (m.fromPhaseId === p.id && !gatesFor(scope).includes(m.gate)) m.gate = ''; });
    if (cleared.length) confirm({ title: t('workflows.phase.change_scope'), body: t('workflows.phase.clear_gates', { gates: [...new Set(cleared.map((m) => gateName(m.gate)))].join(', ') }), action: t('workflows.phase.change_scope'), onConfirm: change }); else change();
  };
  const remove = () => {
    const incoming = draft.moves.filter((m) => m.toPhaseId === phase.id).length;
    const perform = () => { edit((d) => { d.phases = d.phases.filter((p) => p.id !== phase.id); d.moves = d.moves.filter((m) => m.fromPhaseId !== phase.id && m.toPhaseId !== phase.id); }); const next = draft.phases[index + 1] ?? draft.phases[index - 1]; if (next) select(next.id); else backToList(); };
    if (incoming) confirm({ title: t('workflows.phase.delete_title', { name: phase.name }), body: t('workflows.phase.delete_incoming', { count: incoming }), action: t('workflows.phase.delete'), danger: true, onConfirm: perform }); else perform();
  };
  const duplicate = () => {
    const copy = wf.copyWorkflow(draft).phases[index]!; const taken = wf.identifiers(draft); const oldId = copy.id;
    copy.id = wf.newId('phase', taken); taken.add(copy.id); copy.first = false; copy.name = t('workflows.phase.copy_name', { name: copy.name });
    const ids = new Map<string, string>(); copy.blocks.forEach((b) => { const old = b.id; b.id = wf.newId('block', taken); taken.add(b.id); ids.set(old, b.id); });
    edit((d) => { d.phases.splice(index + 1, 0, copy); for (const m of draft.moves.filter((m) => m.fromPhaseId === oldId)) d.moves.push(wf.newMove({ phase: copy.id, block: ids.get(m.fromBlockId) ?? '' }, { phase: m.toPhaseId === oldId ? copy.id : m.toPhaseId, block: m.toPhaseId === oldId ? ids.get(m.toBlockId) ?? '' : m.toBlockId }, m.label, m.by, m.gate)); }); select(copy.id);
  };
  const removeBlock = () => confirm({ title: t('workflows.phase.delete_block_title', { name: block!.name }), body: t('workflows.phase.delete_block_body'), action: t('workflows.phase.delete_block'), danger: true, onConfirm: () => { edit((d) => { inPhase(d).blocks = inPhase(d).blocks.filter((b) => b.id !== block!.id); d.moves = d.moves.filter((m) => !(m.fromPhaseId === phase.id && m.fromBlockId === block!.id) && !(m.toPhaseId === phase.id && m.toBlockId === block!.id)); }); select(phase.id); } });
  return <div class="wfb-detail" ref={pane}>
    <button class="link wfb-mobile-back" type="button" onClick={backToList}><Icon name="chevron-left" size={14} />{t('workflows.editor.text')}</button>
    {block && <button class="link wfb-parent" type="button" onClick={() => select(phase.id)}><Icon name="chevron-left" size={14} />{phase.name}</button>}
    <div class="wfb-phase-head"><label class="wfb-title-label" for="wfb-title">{block ? t('workflows.phase.block_name') : t('workflows.phase.name')}</label>{readOnly ? <h2>{block?.name ?? phase.name}</h2> : <textarea id="wfb-title" class="wfb-title" rows={1} ref={name} onFocus={() => requestAnimationFrame(() => { if (pane.current) pane.current.scrollTop = 0; })} aria-label={block ? t('workflows.phase.block_name') : t('workflows.phase.name')} value={block?.name ?? phase.name} onInput={(e) => { const value = e.currentTarget.value.replace(/\r?\n/g, ' '); edit((d) => { if (block) inBlock(d).name = value; else inPhase(d).name = value; }); }} />}
      {!readOnly && <div class="wfb-inline-actions"><button class="btn icon" type="button" title={t('workflows.phase.earlier')} aria-label={t('workflows.phase.earlier')} disabled={block ? phase.blocks.indexOf(block) === 0 : index === 0} onClick={() => { if (block) edit((d) => { const blocks = inPhase(d).blocks, i = blocks.findIndex((b) => b.id === block.id); const [b] = blocks.splice(i, 1); blocks.splice(i - 1, 0, b!); }); else reorder(phase.id, -1); }}><Icon name="arrow-up" size={14} /></button>
      <button class="btn icon" type="button" title={t('workflows.phase.later')} aria-label={t('workflows.phase.later')} disabled={block ? phase.blocks.indexOf(block) === phase.blocks.length - 1 : index === draft.phases.length - 1} onClick={() => { if (block) edit((d) => { const blocks = inPhase(d).blocks, i = blocks.findIndex((b) => b.id === block.id); const [b] = blocks.splice(i, 1); blocks.splice(i + 1, 0, b!); }); else reorder(phase.id, 1); }}><Icon name="arrow-down" size={14} /></button>
      <Menu class="btn icon" label={t('workflows.phase.actions')} align="end" trigger={<Icon name="ellipsis" size={15} />} items={block ? [{ label: t('workflows.phase.delete_block'), danger: true, onSelect: removeBlock }] : [{ label: t('workflows.phase.duplicate'), onSelect: duplicate }, { label: t('workflows.phase.delete'), danger: true, onSelect: remove }]} /></div>}
    </div>
    {block ? <div class="wfb-props"><span>{t('workflows.phase.role')}</span>{readOnly ? <span class="row"><Icon name={agentIcon(draft, block.agent)} size={14} />{block.agent}</span> : <AgentSelect draft={draft} label={t('workflows.phase.role')} value={block.agent} onChange={(id) => edit((d) => { inBlock(d).agent = id; })} />}</div> : <div class="wfb-props">
      <span>{t('workflows.phase.scope')}</span>{readOnly ? <span>{phase.scope === wf.PhaseScope.PROJECT ? t('workflows.phase.project') : t('workflows.phase.sprint')}</span> : <div class="seg" role="group" aria-label={t('workflows.phase.scope')}>{[wf.PhaseScope.PROJECT, wf.PhaseScope.SPRINT].map((scope) => <button key={scope} type="button" aria-pressed={phase.scope === scope} onClick={() => changeScope(scope)}>{scope === wf.PhaseScope.PROJECT ? t('workflows.phase.project') : t('workflows.phase.sprint')}</button>)}</div>}
      <label for="wfb-lane">{t('workflows.phase.lane')}</label>{readOnly ? <span>{laneName(phase.lane)}</span> : <select class="input" id="wfb-lane" value={phase.lane} onChange={(e) => { const value = Number(e.currentTarget.value); edit((d) => { inPhase(d).lane = value; }); }}>{lanes.map((l) => <option value={l} key={l}>{laneName(l)}</option>)}</select>}
      <span>{t('workflows.phase.lead')}</span>{readOnly ? <span class="row"><Icon name={agentIcon(draft, wf.leadOf(draft, phase))} size={14} />{wf.leadOf(draft, phase)}</span> : <AgentSelect draft={draft} label={t('workflows.phase.lead')} value={wf.leadOf(draft, phase)} onChange={(id) => edit((d) => { inPhase(d).agent = id; })} />}
      <span>{t('workflows.phase.first')}</span>{readOnly ? <span>{phase.first ? t('workflows.common.yes') : t('workflows.common.no')}</span> : <Switch label={t('workflows.phase.first')} on={phase.first} onChange={(on) => edit((d) => { inPhase(d).first = on; if (on) d.phases.filter((p) => p.scope === phase.scope && p.id !== phase.id).forEach((p) => { p.first = false; }); })} />}
    </div>}
    {problems.filter((p) => { const target = problemTarget(draft, p); return target?.phase === phase.id && target.move === undefined && (!block || target.block === block.id); }).map((p) => <p class="wfb-detail-problem wfb-error" key={p.reason}><Icon name="triangle-alert" size={14} />{problemText(draft, p)}</p>)}
    <section class="wfb-section"><div class="wfb-section-head"><h3>{t('workflows.phase.instructions')}</h3><button class="link" type="button" onClick={() => pane.current?.querySelector<HTMLElement>('.wfb-moves-section h3')?.focus()}>{t('workflows.phase.jump_moves')}</button><button class="btn" type="button" aria-pressed={editing} onClick={() => setEditing(!editing)}>{t(editing ? 'workflows.phase.done_editing' : 'workflows.phase.edit_text')}</button>{editing && <span class={bytes > 24576 ? 'wfb-meter wfb-error' : bytes >= 22118 ? 'wfb-meter wfb-warn' : 'wfb-meter muted'}>{t(phase.blocks.length ? 'workflows.phase.total_bytes' : 'workflows.phase.bytes', { size: (bytes / 1024).toFixed(1) })}{bytes > 24576 && ' · ' + t('workflows.phase.too_long')}</span>}</div>
      <p class="wfb-instructions-help">{t('workflows.phase.instructions_hint')}</p>
      {bytes > 24576 && <p class="wfb-limit-help wfb-error">{t('workflows.phase.remove_bytes', { count: bytes - 24576 })}</p>}
      {!(block?.steps ?? phase.steps).trim() && <p class="wfb-empty-instructions muted">{!block && phase.blocks.length ? t('workflows.phase.empty_with_blocks', { count: phase.blocks.length }) : t('workflows.phase.empty_instructions')}</p>}
      {editing ? <><div class="wfb-steps" role="group" aria-label={t('workflows.phase.instructions')}><CodeEditor key={block?.id ?? phase.id} doc={block?.steps ?? phase.steps} path="steps.md" scrollLabel={t('workflows.phase.instructions')} wrap readOnly={readOnly} onSave={save} onChange={(text) => edit((d) => { if (block) inBlock(d).steps = text; else inPhase(d).steps = text; })} /></div>
      {!readOnly && <p class="wfb-placeholder muted">{t('workflows.phase.syntax')}</p>}</> : <StepList text={block?.steps ?? phase.steps} />}
    </section>
    {!block && <section class="wfb-section"><div class="wfb-section-head"><h3>{t('workflows.phase.blocks')}</h3>{!readOnly && <button class="btn" type="button" disabled={phase.blocks.length >= 32} onClick={() => { const b = wf.newBlock(draft, t('workflows.phase.new_block')); edit((d) => { inPhase(d).blocks.push(b); }); select(phase.id, b.id); }}><Icon name="plus" size={14} />{t('workflows.phase.add_block')}</button>}</div>
      {phase.blocks.length ? <ul>{phase.blocks.map((b) => <li key={b.id}><button class="wfb-block-item" type="button" onClick={() => select(phase.id, b.id)}><Icon name={agentIcon(draft, b.agent)} size={14} /><span class="wfb-block-name">{b.name}</span><span class="muted">{b.agent}</span><span class="muted num">{t('workflows.phase.block_bytes', { size: (new TextEncoder().encode(b.steps).length / 1024).toFixed(1) })}</span><Icon name="chevron-right" size={14} /></button></li>)}</ul> : <p class="muted">{t('workflows.phase.implicit', { role: wf.leadOf(draft, phase) })}</p>}
    </section>}
    <section class="wfb-section"><h3>{t('workflows.requires.title')}</h3><Requirements requires={(block ?? phase).requires} readOnly={readOnly} change={(next) => edit((d) => { (block ? inBlock(d) : inPhase(d)).requires = next; })} /></section>
    <Moves problems={problems} key={phase.id + ':' + (block?.id ?? '')} draft={draft} phase={phase} block={block} edit={edit} select={select} selectTransition={selectTransition} readOnly={readOnly} />
    {!readOnly && <button type="button" class="btn danger wfb-delete" onClick={block ? removeBlock : remove}>{t(block ? 'workflows.phase.delete_block' : 'workflows.phase.delete')}</button>}
  </div>;
}
