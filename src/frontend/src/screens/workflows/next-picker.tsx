import { useId, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { Dialog } from '../../ui';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { gateHint, gateName, gatesFor, laneColor, laneName, roleName } from './shared';
import { nextStepChoices, type NextStepChoice, type NextStepRequest } from './next-step';
import { Popover } from './popover';

export function NextPicker({ draft, templates, loading, failed, request, phone, close, changeRequest, pick, edit }: { draft: wf.Workflow; templates: wf.Workflow | null; loading: boolean; failed: boolean; request: NextStepRequest; phone: boolean; close: (restoreFocus?: boolean) => void; changeRequest: (request: NextStepRequest) => void; pick: (choice: NextStepChoice) => void; edit: (change: (draft: wf.Workflow) => void) => void }) {
  const [query, setQuery] = useState(''), [active, setActive] = useState(-1);
  const list = useRef<HTMLDivElement>(null), id = useId();
  useLayoutEffect(() => { const frame = requestAnimationFrame(() => document.getElementById(id + '-search')?.focus()); return () => cancelAnimationFrame(frame); }, []);
  const choices = nextStepChoices(draft, templates, request, query);
  const move = request.rules === undefined ? undefined : draft.moves[request.rules];
  const title = t(move ? 'workflows.next.why' : 'workflows.next.title');
  useLayoutEffect(() => { list.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }); }, [active]);
  const summary = (p: wf.WorkflowPhase) => p.blocks.length ? p.blocks.map((b) => roleName(b.role)).join(' → ') : t('workflows.phase.doer') + ' · ' + t('workflows.phase.step_count', { count: p.steps.split(/\r?\n/).filter((line) => line.trim()).length });
  const content = <>
    <div class="wfb-section-head"><b>{title}</b><span class="grow" />{!phone && <button type="button" class="btn icon" aria-label={t('workflows.next.close')} onClick={() => close()}><Icon name="x" size={14} /></button>}</div>
    {move ? <>
      <label class="field"><span>{t('workflows.moves.label')}</span><input class="input" value={move.label} onInput={(e) => { const label = e.currentTarget.value; edit((d) => { d.moves[request.rules!]!.label = label; }); }} /></label>
      <label class="field"><span>{t('workflows.moves.by')}</span><select class="input" value={move.by} onChange={(e) => { const by = Number(e.currentTarget.value); edit((d) => { d.moves[request.rules!]!.by = by; }); }}><option value={wf.MoveActor.LEAD}>{t('workflows.moves.lead')}</option><option value={wf.MoveActor.OWNER}>{t('workflows.moves.owner')}</option></select></label>
      <label class="field"><span>{t('workflows.moves.gate')}</span><select class="input" value={move.gate} onChange={(e) => { const gate = e.currentTarget.value; edit((d) => { d.moves[request.rules!]!.gate = gate; }); }}><option value="">{t('workflows.moves.no_gate')}</option>{gatesFor(request.scope).map((gate) => <option value={gate} key={gate}>{gateName(gate)}</option>)}</select>{move.gate && <small>{gateHint(move.gate)}</small>}</label>
      <button type="button" class="btn primary" onClick={() => close()}>{t('workflows.phase.done_editing')}</button>
    </> : <>
      <input id={id + '-search'} class="input" type="search" role="combobox" list={undefined} aria-label={t('workflows.next.search')} placeholder={t('workflows.next.search')} aria-autocomplete="list" aria-expanded="true" aria-controls={id} aria-activedescendant={choices[active] ? id + '-' + choices[active]!.id : undefined} value={query} onInput={(e) => { setQuery(e.currentTarget.value); setActive(-1); }} onKeyDown={(e) => {
        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); setActive((i) => choices.length ? (i + (e.key === 'ArrowDown' ? 1 : i < 0 ? 0 : -1) + choices.length) % choices.length : -1); }
        else if (e.key === 'Enter' && choices[active]) { e.preventDefault(); pick(choices[active]!); }
      }} />
      {request.toolbar && <label class="field"><span>{t('workflows.next.column')}</span><select class="input" value={request.scope} onChange={(e) => { const scope = Number(e.currentTarget.value); setQuery(''); setActive(-1); changeRequest({ ...request, scope, source: draft.phases.filter((p) => p.scope === scope).at(-1)?.id ?? '' }); }}>{[wf.PhaseScope.PROJECT, wf.PhaseScope.SPRINT].map((scope) => <option key={scope} value={scope}>{t(scope === wf.PhaseScope.PROJECT ? 'workflows.phase.project' : 'workflows.phase.sprint')}</option>)}</select></label>}
      {loading && <p role="status">{t('workflows.next.loading')}</p>}{failed && <p role="status">{t('workflows.next.failed')}</p>}
      <div id={id} class="wfb-next-list" role="listbox" aria-label={title} ref={list}>
        {(['suggested', 'workers', 'existing', 'blank'] as const).map((group) => {
          const rows = choices.filter((c) => c.group === group);
          return rows.length > 0 && <div key={group} role="group" aria-labelledby={id + '-' + group}><div class="menu-label" id={id + '-' + group}>{t(`workflows.next.${group}`)}</div>{rows.map((c) => <button type="button" role="option" tabindex={-1} id={id + '-' + c.id} key={c.id} aria-selected={choices.indexOf(c) === active} data-active={choices.indexOf(c) === active} class="menu-item wfb-next-option" disabled={c.role !== undefined && draft.phases.find((p) => p.id === request.source)!.blocks.length >= 32} style={c.phase ? { '--wfb-lane': laneColor(c.phase.lane) } : undefined} onPointerMove={() => setActive(choices.indexOf(c))} onPointerDown={(e) => e.preventDefault()} onClick={() => pick(c)}>
            <b>{c.name}</b>{c.phase && <small>{summary(c.phase)} · {laneName(c.phase.lane)}</small>}<span>{c.description}</span>
          </button>)}</div>;
        })}
        {!choices.length && <p class="wfb-empty">{t('workflows.next.empty')}</p>}
      </div>
    </>}
  </>;
  return phone ? <Dialog title={title} size="wfb-next-sheet" initialFocus="[role=combobox]" onClose={close}>{content}</Dialog> : <Popover title={title} anchor={request.anchor} trigger={request.trigger} ghost={!!request.ghost} close={close}>{content}</Popover>;
}
