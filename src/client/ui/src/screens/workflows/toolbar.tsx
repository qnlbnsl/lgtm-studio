import { useState } from 'preact/hooks';
import { Popover } from './popover';
import type { NextStepRequest } from './next-step';
import { Icon } from '../../lib';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { PhaseOptions } from './transition';
import type { Tab } from './shared';

export function EditorToolbar({ draft, tab, view, selected, transition, add, connect, rule, readOnly, labels, setLabels, zoom, setZoom, fit, details }: { draft: wf.Workflow; tab: Tab; view: (tab: Tab) => void; selected: string; transition: boolean; add: (request: NextStepRequest) => void; connect: (from: string, to: string) => void; rule: () => void; readOnly: boolean; labels: boolean; setLabels: (on: boolean) => void; zoom: number; setZoom: (zoom: number) => void; fit: () => void; details: () => void }) {
  const [open, setOpen] = useState<'transition' | null>(null);
  const [from, setFrom] = useState(''), [to, setTo] = useState('');
  return <div class="wfb-editor-tools" role="toolbar" aria-label={t('workflows.editor.tools')}>
    <div class="seg wfb-view-toggle" role="group" aria-label={t('workflows.editor.view')}><button type="button" class="wfb-diagram-toggle" aria-pressed={tab === 'diagram'} onClick={() => view('diagram')}>{t('workflows.editor.diagram')}</button><button type="button" aria-pressed={tab === 'text'} onClick={() => view('text')}>{t('workflows.editor.text')}</button><button type="button" aria-pressed={tab === 'steps'} onClick={() => view('steps')}>{t('workflows.editor.steps')}</button><button type="button" aria-pressed={tab === 'agents'} onClick={() => view('agents')}>{t('workflows.editor.agents')}</button></div>
    {(tab === 'diagram' || tab === 'text') && <>
    {!readOnly && <><button class="btn" type="button" onClick={(e) => { setOpen(null); const trigger = e.currentTarget; const scope = draft.phases.find((p) => p.id === selected)?.scope ?? wf.PhaseScope.SPRINT; add({ source: draft.phases.filter((p) => p.scope === scope).at(-1)?.id ?? '', scope, toolbar: true, anchor: trigger.getBoundingClientRect(), trigger }); }}><Icon name="plus" size={14} />{t('workflows.phase.add')}</button>
    <div class="wfb-add-anchor"><button class="btn" type="button" disabled={!draft.phases.length} aria-expanded={open === 'transition'} onClick={() => { setFrom((selected || draft.phases[0]?.id || '') + '|'); setTo((draft.phases.find((p) => p.id !== selected)?.id || draft.phases[0]?.id || '') + '|'); setOpen(open === 'transition' ? null : 'transition'); }}><Icon name="arrow-right" size={14} />{t('workflows.moves.add')}</button>{open === 'transition' && <Popover title={t('workflows.moves.add')} close={() => setOpen(null)}><label class="field"><span>{t('workflows.moves.from')}</span><select class="input" value={from} onChange={(e) => setFrom(e.currentTarget.value)}><PhaseOptions draft={draft} /></select></label><label class="field"><span>{t('workflows.moves.to')}</span><select class="input" value={to} onChange={(e) => setTo(e.currentTarget.value)}><PhaseOptions draft={draft} /></select></label><button class="btn primary" type="button" onClick={() => { setOpen(null); connect(from, to); }}>{t('workflows.moves.add')}</button></Popover>}</div>
    <span title={!transition ? t('workflows.rule.select_transition') : undefined}><button class="btn" type="button" disabled={!transition} onClick={rule}><Icon name="plus" size={14} />{t('workflows.rule.add')}</button></span></>}
    <label class="wfb-diagram-tool wfb-label-toggle"><input type="checkbox" checked={labels} onChange={(e) => setLabels(e.currentTarget.checked)} />{t('workflows.map.labels')}</label>
    <div class="wfb-diagram-tool wfb-zoom"><button class="btn" type="button" onClick={fit}>{t('workflows.map.fit')}</button><button class="btn icon" type="button" aria-label={t('workflows.map.zoom_out')} title={t('workflows.map.zoom_out')} disabled={zoom <= .1} onClick={() => setZoom(Math.max(.1, zoom - .1))}><Icon name="minus" size={14} /></button><output aria-label={t('workflows.map.zoom')}>{Math.round(zoom * 100)}%</output><button class="btn icon" type="button" aria-label={t('workflows.map.zoom_in')} title={t('workflows.map.zoom_in')} disabled={zoom >= 1.5} onClick={() => setZoom(Math.min(1.5, zoom + .1))}><Icon name="plus" size={14} /></button></div>
</>}
    <button class="btn wfb-details-control" type="button" onClick={details}><Icon name="sliders-horizontal" size={14} />{t('workflows.editor.details')}</button>
  </div>;
}
