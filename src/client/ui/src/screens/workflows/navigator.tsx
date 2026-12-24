import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import type { NextStepRequest } from './next-step';
import { back, laneName, type Problem, problemTarget, agentIcon, type Select } from './shared';

export function Navigator({ draft, selected, block, select, problems, readOnly, add, reorder }: { draft: wf.Workflow; selected: string; block: string; select: Select; problems: Problem[]; readOnly: boolean; add: (request: NextStepRequest) => void; reorder: (id: string, delta: number) => void }) {
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(block ? [selected] : []));
  const host = useRef<HTMLElement>(null);
  const [arcs, setArcs] = useState<{ from: number; to: number; target: string; gate: boolean; owner: boolean; back: boolean }[]>([]);
  const [height, setHeight] = useState(0);
  useLayoutEffect(() => { if (block) setExpanded((old) => new Set([...old, selected])); }, [block, selected]);
  useLayoutEffect(() => {
    const container = host.current; if (!container) return;
    const measure = () => {
      const top = container.getBoundingClientRect().top - container.scrollTop;
      const y = (id: string) => { const row = container.querySelector<HTMLElement>(`[data-phase="${CSS.escape(id)}"]`); const r = row?.getBoundingClientRect(); return r ? r.top - top + r.height / 2 : undefined; };
      const from = y(selected); setHeight(container.scrollHeight);
      setArcs(from === undefined ? [] : draft.moves.filter((m) => m.fromPhaseId === selected).flatMap((m) => { const to = y(m.toPhaseId); return to === undefined ? [] : [{ from, to, target: m.toPhaseId, gate: !!m.gate, owner: m.by === wf.MoveActor.OWNER, back: back(draft, m) }]; }));
    };
    measure(); const observer = new ResizeObserver(measure); observer.observe(container); container.querySelectorAll('[data-phase]').forEach((el) => observer.observe(el)); return () => observer.disconnect();
  }, [draft, selected, expanded]);
  const toggle = (id: string, open: boolean) => setExpanded((old) => { const next = new Set(old); if (open) next.add(id); else next.delete(id); return next; });
  const problem = (id: string, b?: string) => problems.some((p) => { const target = problemTarget(draft, p); return target?.phase === id && (!b || target.block === b); });
  const keyboard = (e: KeyboardEvent, id: string, b = '') => {
    if (e.altKey && ['ArrowUp', 'ArrowDown'].includes(e.key) && !readOnly && !b) { e.preventDefault(); reorder(id, e.key === 'ArrowUp' ? -1 : 1); return; }
    const rows = [...host.current!.querySelectorAll<HTMLButtonElement>('[data-select]')]; const at = rows.indexOf(e.currentTarget as HTMLButtonElement);
    const pick = (row: HTMLButtonElement | undefined) => { if (!row) return; select(row.dataset.select!, row.dataset.block ?? ''); row.focus(); };
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); pick(rows[at + (e.key === 'ArrowDown' ? 1 : -1)]); }
    if (e.key === 'ArrowRight' && !b) { e.preventDefault(); toggle(id, true); }
    if (e.key === 'ArrowLeft') { e.preventDefault(); if (b) { select(id); rows.find((r) => r.dataset.select === id && !r.dataset.block)?.focus(); } else toggle(id, false); }
    if (e.key === 'Home' || e.key === 'End') { e.preventDefault(); pick(rows[e.key === 'Home' ? 0 : rows.length - 1]); }
  };
  return <nav class="wfb-nav" ref={host} aria-label={t('workflows.phase.navigation')} data-main>
    <svg class="wfb-arcs" aria-hidden="true" height={height}>{[...arcs].sort((a, b) => Math.abs(b.to - b.from) - Math.abs(a.to - a.from)).map((arc, i) => {
      const gutter = parseFloat(getComputedStyle(host.current!).getPropertyValue('--space-9'));
      const unit = parseFloat(getComputedStyle(host.current!).getPropertyValue('--space-1'));
      const x = unit + i * Math.min(unit * 2, (gutter - unit * 3) / Math.max(1, arcs.length - 1)), end = gutter - unit / 2;
      const direction = arc.to >= arc.from ? 1 : -1;
      const markY = arc.to - direction * Math.min(unit * 3, Math.abs(arc.to - arc.from) / 2);
      return <g key={i} data-to={arc.target} class={arc.owner ? 'wfb-owner-arc' : ''}>
        <path d={`M ${end} ${arc.from} H ${x} V ${arc.to} H ${end}`} fill="none" stroke="currentColor" stroke-dasharray={arc.back ? '3 3' : undefined} />
        <path d={`M ${end - unit} ${arc.to - unit} L ${end} ${arc.to} L ${end - unit} ${arc.to + unit}`} fill="none" stroke="currentColor" />
        {(arc.gate || arc.owner) && <g transform={`translate(${Math.max(0, x - unit * 1.5)},${markY - unit * 1.5})`}>
          <rect width={unit * 3} height={unit * (arc.gate && arc.owner ? 6 : 3)} fill="var(--color-bg)" />
          <Icon name={arc.gate ? 'lock' : 'user'} size={unit * 3} />
          {arc.gate && arc.owner && <g transform={`translate(0,${unit * 3})`}><Icon name="user" size={unit * 3} /></g>}
        </g>}
      </g>;
    })}</svg>
    {[wf.PhaseScope.PROJECT, wf.PhaseScope.SPRINT].map((scope) => <div key={scope}><h2 class="wfb-group">{scope === wf.PhaseScope.PROJECT ? t('workflows.phase.project') : t('workflows.phase.sprint')}</h2>
      {draft.phases.filter((p) => p.scope === scope).map((p) => <div key={p.id}><div class="wfb-nav-line" data-phase={p.id}>
        {p.blocks.length ? <button class="wfb-disclose" type="button" aria-label={t('workflows.phase.disclose', { name: p.name })} aria-expanded={expanded.has(p.id)} onClick={() => toggle(p.id, !expanded.has(p.id))}><Icon name={expanded.has(p.id) ? 'chevron-down' : 'chevron-right'} size={13} /></button> : <span class="wfb-disclose" />}
        <button type="button" class="wfb-nav-row" data-select={p.id} aria-label={[p.name, p.first && t('workflows.phase.first_tag'), laneName(p.lane), problem(p.id) && '·', problem(p.id) && t('workflows.phase.has_problem')].filter(Boolean).join(' ')} aria-current={selected === p.id && !block ? 'true' : undefined} onClick={() => select(p.id)} onKeyDown={(e) => keyboard(e, p.id)}>{problem(p.id) ? <Icon name="triangle-alert" size={14} class="wfb-error" /> : <span class="wfb-dot" />}<span class="wfb-nav-name">{p.name}{p.first && <> <small class="wfb-first">{t('workflows.phase.first_tag')}</small></>}</span>{' '}<span class="wfb-lane" title={t('workflows.phase.lane')}>{laneName(p.lane)}</span></button>
      </div>
        {expanded.has(p.id) && p.blocks.map((b) => <button class="wfb-nav-row wfb-block-row" type="button" key={b.id} data-select={p.id} data-block={b.id} aria-current={selected === p.id && block === b.id ? 'true' : undefined} aria-label={b.name + (problem(p.id, b.id) ? ' · ' + t('workflows.phase.has_problem') : '')} onClick={() => select(p.id, b.id)} onKeyDown={(e) => keyboard(e, p.id, b.id)}><Icon name={agentIcon(draft, b.agent)} size={14} /><span class="wfb-nav-name">{b.name}</span>{problem(p.id, b.id) && <Icon name="triangle-alert" size={14} class="wfb-error" />}</button>)}
      {!readOnly && <button class="wfb-after-phase" data-after={p.id} type="button" aria-label={t('workflows.next.after') + ': ' + p.name} onClick={(e) => add({ source: p.id, scope: p.scope, anchor: e.currentTarget.getBoundingClientRect(), trigger: e.currentTarget })}><Icon name="plus" size={14} />{t('workflows.next.after')}</button>}
      </div>)}
      {!readOnly && <button class="wfb-add-phase" type="button" onClick={(e) => add({ source: draft.phases.filter((p) => p.scope === scope).at(-1)?.id ?? '', scope, toolbar: true, anchor: e.currentTarget.getBoundingClientRect(), trigger: e.currentTarget })}><Icon name="plus" size={14} />{t('workflows.phase.add')}</button>}
    </div>)}
    {!draft.phases.length && <p class="wfb-empty muted">{t('workflows.phase.none')}</p>}
    <div class="wfb-nav-legend"><span>→ {t('workflows.map.forward')}</span><span>↶ {t('workflows.map.back')}</span><span><Icon name="lock" size={12} />{t('workflows.moves.gate')}</span><span><Icon name="user" size={12} />{t('workflows.moves.owner')}</span></div>
  </nav>;
}
