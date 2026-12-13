import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { Empty } from '../../ui';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { back, gateName, laneName, laneColor, roleName, sideName, type Problem, type Select } from './shared';

type Point = { x: number; y: number };
type Band = { scope: wf.PhaseScope; top: number; bottom: number; nodeH: number; column: number };
type Route = { m: wf.WorkflowMove; kind: 'direct' | 'arc' | 'cross'; track: number; points: Point[]; label: string; x: number; y: number; width: number };

// Measure the excerpt again when fonts or text spacing change. The full message
// stays in the phase panel, while the node always contains one readable line.
function InstructionLine({ text }: { text: string }) {
  const host = useRef<HTMLElement>(null), [excerpt, setExcerpt] = useState('');
  useLayoutEffect(() => {
    const el = host.current!;
    const measure = () => {
      const css = getComputedStyle(el), canvas = document.createElement('canvas').getContext('2d')!;
      canvas.font = `${css.fontWeight} ${css.fontSize} ${css.fontFamily}`;
      const tracking = parseFloat(css.letterSpacing) || 0, spacing = parseFloat(css.wordSpacing) || 0;
      const width = (s: string) => canvas.measureText(s).width + s.length * tracking + (s.match(/\s/g)?.length ?? 0) * spacing;
      let line = text.trim().split('\n')[0] ?? '';
      if (width(line) > el.clientWidth) { let lo = 0, hi = line.length; while (lo < hi) { const mid = Math.ceil((lo + hi) / 2); if (width(line.slice(0, mid) + '…') <= el.clientWidth) lo = mid; else hi = mid - 1; } line = line.slice(0, lo).trimEnd() + '…'; }
      setExcerpt(line);
    };
    measure(); const observer = new ResizeObserver(measure); observer.observe(el);
    return () => observer.disconnect();
  }, [text]);
  return <small ref={host} class={text.trim() ? 'wfb-map-instructions muted' : 'wfb-map-instructions wfb-warn'} title={text.trim().split('\n')[0]}>{text.trim() ? excerpt : t('workflows.phase.no_instructions')}</small>;
}

export function WorkflowMap({ draft, selected, selectedTransition, select, selectTransition, problems, labels, zoom, setZoom, fitKey, connect, readOnly }: { draft: wf.Workflow; selected: string; selectedTransition: number | null; select: Select; selectTransition: (index: number) => void; problems: Problem[]; labels: boolean; zoom: number; setZoom: (zoom: number) => void; fitKey: number; connect: (from: string, to: string) => void; readOnly: boolean }) {
  const [focusedTransition, setFocusedTransition] = useState<number | null>(null);
  const [focused, setFocused] = useState<string | null>(null);
  const [hovered, hover] = useState<string | null>(null);
  const host = useRef<HTMLDivElement>(null);
  const chart = useRef<HTMLDivElement>(null);
  const [drag, setDrag] = useState<{ from: string; x: number; y: number } | null>(null);
  useLayoutEffect(() => { if (!fitKey) return; const pane = host.current, content = chart.current; if (!pane || !content) return; const w = content.offsetWidth, h = content.offsetHeight; setZoom(Math.max(.5, Math.min(1, (pane.clientWidth - 16) / w, (pane.clientHeight - 16) / h))); pane.scrollTo(0, 0); }, [fitKey]);
  const [overflow, setOverflow] = useState(false);
  const [, setFontVersion] = useState(0);
  useLayoutEffect(() => {
    const pane = host.current; if (!pane) return;
    const measure = () => setOverflow(pane.scrollWidth > pane.clientWidth + 1 || pane.scrollHeight > pane.clientHeight + 1);
    let frame = 0;
    const observer = new ResizeObserver(() => { cancelAnimationFrame(frame); frame = requestAnimationFrame(measure); });
    measure();
    observer.observe(pane); observer.observe(pane.firstElementChild!);
    let active = true;
    void document.fonts.ready.then(() => { if (active) setFontVersion((v) => v + 1); });
    return () => { active = false; cancelAnimationFrame(frame); observer.disconnect(); };
  }, [draft, zoom]);
  useLayoutEffect(() => { const target = host.current?.querySelector<HTMLElement | SVGElement>('.wfb-map-node[aria-current="true"], .wfb-map-hit[aria-pressed="true"]'); target?.scrollIntoView({ block: 'nearest', inline: 'nearest' }); }, [selected, selectedTransition]);
  if (!draft.phases.length) return <Empty title={t('workflows.phase.none')} />;
  const css = getComputedStyle(document.documentElement);
  const size = (token: string) => parseFloat(css.getPropertyValue(token));
  const unit = size('--space-1'), pitch = size('--space-5'), pad = size('--space-4');
  const nodeW = size('--space-11') * 4, startW = size('--space-8') * 2, gap = size('--space-10') * 2;
  const captionH = size('--space-6'), labelH = size('--space-4'), icon = size('--space-3');
  const canvas = document.createElement('canvas').getContext('2d')!;
  canvas.font = `${size('--text-xs')}px ${css.getPropertyValue('--font-body')}`;
  const textWidth = (s: string) => canvas.measureText(s).width;
  const markWidth = (m: wf.WorkflowMove) => (Number(!!m.gate) + 1) * (icon + unit);
  const labelWidth = (m: wf.WorkflowMove, label = m.label) => textWidth(label) + markWidth(m) + unit * 2;
  const phases = new Map(draft.phases.map((p) => [p.id, p]));
  const allMoves = draft.moves.filter((m) => phases.has(m.fromPhaseId) && phases.has(m.toPhaseId));
  const scopes = [wf.PhaseScope.PROJECT, wf.PhaseScope.SPRINT];
  const peers = (scope: wf.PhaseScope) => draft.phases.filter((p) => p.scope === scope);
  const cross = (m: wf.WorkflowMove) => phases.get(m.fromPhaseId)!.scope !== phases.get(m.toPhaseId)!.scope;
  const direct = (m: wf.WorkflowMove) => {
    const row = peers(phases.get(m.fromPhaseId)!.scope);
    return !cross(m) && row.findIndex((p) => p.id === m.toPhaseId) === row.findIndex((p) => p.id === m.fromPhaseId) + 1;
  };
  const span = (m: wf.WorkflowMove) => {
    const row = peers(phases.get(m.fromPhaseId)!.scope);
    return Math.abs(row.findIndex((p) => p.id === m.fromPhaseId) - row.findIndex((p) => p.id === m.toPhaseId));
  };
  const dense = scopes.filter((scope) => allMoves.filter((m) => phases.get(m.fromPhaseId)!.scope === scope).length > 12);
  const active = focused ?? (selectedTransition !== null ? draft.moves[selectedTransition]?.fromPhaseId : selected);
  const activeIn = (scope: wf.PhaseScope) => peers(scope).find((p) => p.id === active) ?? peers(scope)[0];
  const moves = allMoves.filter((m) => !dense.includes(phases.get(m.fromPhaseId)!.scope) || direct(m) || m.fromPhaseId === activeIn(phases.get(m.fromPhaseId)!.scope)?.id);
  const shortLabel = (label: string) => [...label].length > 16 ? [...label].slice(0, 15).join('').trimEnd() + '…' : label;
  const shownLabel = (m: wf.WorkflowMove) => { if (!labels) return ''; const row = peers(wf.PhaseScope.SPRINT); const repeat = m.fromPhaseId === row.at(-1)?.id && m.toPhaseId === row[0]?.id; return (repeat ? t('workflows.map.next_sprint') + ' · ' : '') + shortLabel(m.label); };
  const visibleWidth = (m: wf.WorkflowMove) => labelWidth(m, shownLabel(m));
  // A full single-line arc label must fit even on the shortest return arc.
  // Longer stress labels widen the row, rather than increasing the 20-pixel track pitch.
  const columns = new Map(scopes.map((scope) => [scope, Math.max(nodeW + gap, ...moves.filter((m) => direct(m) && phases.get(m.fromPhaseId)!.scope === scope).map((m) => nodeW + visibleWidth(m) + pad * 2), ...moves.filter((m) => !direct(m) && !cross(m) && phases.get(m.fromPhaseId)!.scope === scope).map((m) => (visibleWidth(m) + pad * 2) / Math.max(1, span(m))))]));
  const width = Math.max(...scopes.map((scope) => pad * 2 + startW + nodeW + (peers(scope).length - 1) * columns.get(scope)!));
  const points = new Map<string, Point>();
  const tracks = new Map<wf.WorkflowMove, number>();
  const bands: Band[] = [];
  const crossMoves = moves.filter(cross);
  let cursor = 0;
  for (const scope of scopes) {
    const row = peers(scope);
    const column = columns.get(scope)!;
    const arcs = moves.filter((m) => !cross(m) && !direct(m) && phases.get(m.fromPhaseId)!.scope === scope);
    const ordered = (backward: boolean) => arcs.filter((m) => back(draft, m) === backward).sort((a, b) => span(a) - span(b));
    const above = ordered(false), below = ordered(true);
    canvas.font = `${size('--text-sm')}px ${css.getPropertyValue('--font-body')}`;
    const lines = (name: string) => {
      let count = 1, current = '';
      const limit = nodeW - unit * 5;
      for (const word of name.split(/\s+/)) {
        const next = current ? current + ' ' + word : word;
        if (current && canvas.measureText(next).width > limit) { count++; current = word; } else current = next;
        if (canvas.measureText(current).width > limit) {
          const long = current; current = '';
          for (const char of long) {
            if (canvas.measureText(current + char).width > limit) { count++; current = char; } else current += char;
          }
        }
      }
      return count;
    };
    const parallel = Math.max(1, ...moves.filter(direct).filter((m) => phases.get(m.fromPhaseId)!.scope === scope).map((m) => moves.filter((n) => direct(n) && n.fromPhaseId === m.fromPhaseId && n.toPhaseId === m.toPhaseId).length));
    const nodeH = Math.max(size('--space-12') * 3, (parallel + 1) * (pitch + unit), ...row.map((p) => (lines(p.name) + 4) * size('--text-sm') * size('--leading-body') + pad + unit * 8));
    canvas.font = `${size('--text-xs')}px ${css.getPropertyValue('--font-body')}`;
    const top = cursor, rowY = top + captionH + (above.length + 1) * pitch;
    row.forEach((p, i) => points.set(p.id, { x: pad + startW + i * column, y: rowY }));
    above.forEach((m, i) => tracks.set(m, rowY - (i + 1) * pitch));
    below.forEach((m, i) => tracks.set(m, rowY + nodeH + captionH + (i + 1) * pitch));
    const bottom = rowY + nodeH + captionH + (below.length + 1) * pitch;
    bands.push({ scope, top, bottom, nodeH, column });
    cursor = bottom + (scope === wf.PhaseScope.PROJECT ? (crossMoves.length + 1) * pitch : 0);
  }
  const routes: Route[] = moves.map((m) => {
    const a = points.get(m.fromPhaseId)!, b = points.get(m.toPhaseId)!;
    const band = bands.find((s) => s.scope === phases.get(m.fromPhaseId)!.scope)!;
    if (cross(m)) {
      // Cross-scope moves use one vertical spine at the source column.
      // Its landing is named explicitly even when the destination has a different x position.
      const down = a.y < b.y, targetBand = bands.find((s) => s.scope === phases.get(m.toPhaseId)!.scope)!;
      const x = a.x + nodeW / 2, track = bands[0]!.bottom + (crossMoves.indexOf(m) + 1) * pitch;
      const label = shownLabel(m);
      return { m, kind: 'cross', track, points: [{ x, y: down ? band.bottom : band.top }, { x, y: down ? targetBand.top : targetBand.bottom }], label, x: x - unit * 2, y: track, width: labelWidth(m, label) };
    }
    if (direct(m)) {
      const pair = moves.filter((n) => direct(n) && n.fromPhaseId === m.fromPhaseId && n.toPhaseId === m.toPhaseId);
      const y = a.y + band.nodeH * (pair.indexOf(m) + 1) / (pair.length + 1);
      const label = shownLabel(m), w = labelWidth(m, label);
      return { m, kind: 'direct', track: y, points: [{ x: a.x + nodeW, y }, { x: b.x, y }], label, x: (a.x + nodeW + b.x - w) / 2, y: y - icon, width: w };
    }
    const backward = back(draft, m), track = tracks.get(m)!;
    const ax = a.x + nodeW / 2, bx = b.x + nodeW / 2;
    // Give parallel endpoints separate attachment points along the node edge.
    const slot = (id: string) => {
      const attached = moves.filter((n) => !direct(n) && !cross(n) && back(draft, n) === backward && (n.fromPhaseId === id || n.toPhaseId === id));
      return (attached.indexOf(m) - (attached.length - 1) / 2) * Math.min(unit * 2, nodeW / (attached.length + 1));
    };
    const edge = (id: string) => {
      const attached = moves.filter((n) => !direct(n) && !cross(n) && back(draft, n) === backward && (n.fromPhaseId === id || n.toPhaseId === id));
      return unit * 2 + (attached.indexOf(m) + 1) / (attached.length + 1) * unit * 3;
    };
    // Return legs hug the node corners so the lane caption stays clear.
    const sourceX = backward ? a.x + nodeW - edge(m.fromPhaseId) : ax + slot(m.fromPhaseId);
    const targetX = backward ? b.x + edge(m.toPhaseId) : bx + slot(m.toPhaseId);
    const y = a.y + (backward ? band.nodeH : 0);
    const self = m.fromPhaseId === m.toPhaseId;
    const leftX = self ? a.x + unit * 2 : sourceX, rightX = self ? a.x + nodeW - unit * 2 : targetX;
    return { m, kind: 'arc', track, points: [{ x: leftX, y }, { x: leftX, y: track }, { x: rightX, y: track }, { x: rightX, y }], label: shownLabel(m), x: (leftX + rightX - visibleWidth(m)) / 2, y: track, width: visibleWidth(m) };
  });
  const annotations = routes.filter((r) => r.width > 0);
  // Detour vertical legs around other labels. Painting text over a crossing would
  // conceal the crossing without actually keeping the routes clear of the label.
  const pathOf = (route: Route) => {
    let path = `M ${route.points[0]!.x} ${route.points[0]!.y}`;
    for (let i = 1; i < route.points.length; i++) {
      const a = route.points[i - 1]!, b = route.points[i]!;
      if (a.x === b.x) {
        const down = b.y > a.y;
        const obstacles = annotations.filter((r) => r !== route && a.x >= r.x - unit && a.x <= r.x + r.width + unit && r.y - labelH / 2 > Math.min(a.y, b.y) && r.y + labelH / 2 < Math.max(a.y, b.y)).sort((c, d) => down ? c.y - d.y : d.y - c.y);
        for (const r of obstacles) {
          const enter = r.y - (down ? 1 : -1) * (labelH / 2 + unit / 2), leave = r.y + (down ? 1 : -1) * (labelH / 2 + unit / 2);
          const detour = a.x - r.x < r.x + r.width - a.x ? r.x - unit : r.x + r.width + unit;
          path += ` V ${enter} H ${detour} V ${leave} H ${a.x}`;
        }
      }
      path += ` L ${b.x} ${b.y}`;
    }
    return path;
  };
  const nameOf = (m: wf.WorkflowMove) => `${sideName(draft, m.fromPhaseId, m.fromBlockId)} → ${sideName(draft, m.toPhaseId, m.toBlockId)}: ${m.label} · ${m.by === wf.MoveActor.OWNER ? t('workflows.moves.owner') : t('workflows.moves.lead')}${m.gate ? ' · ' + gateName(m.gate) : ''}`;
  const opacity = (m: wf.WorkflowMove) => hovered && m.fromPhaseId !== hovered && m.toPhaseId !== hovered ? .3 : 1;
  const chartWidth = Math.max(width, ...annotations.map((r) => r.x + r.width + pad));
  const issue = (m: wf.WorkflowMove) => problems.some((p) => p.move === draft.moves.indexOf(m));
  const phaseIssue = (id: string) => problems.some((p) => p.phase === id && p.move === undefined);
  const pick = (e: KeyboardEvent, action: () => void) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); action(); } };
  const actorIcon = (m: wf.WorkflowMove) => m.by === wf.MoveActor.OWNER ? 'user' : 'bot';
  const repeat = (scope: wf.PhaseScope) => { const row = peers(scope); return allMoves.find((m) => m.fromPhaseId === row.at(-1)?.id && m.toPhaseId === row[0]?.id); };

  return <div class="wfb-map">
    <div class="wfb-map-key"><div class="wfb-map-legend"><span><Icon name="user" size={icon} />{t('workflows.moves.owner')}</span><span><Icon name="bot" size={icon} />{t('workflows.moves.lead')}</span><span><Icon name="lock" size={icon} />{t('workflows.moves.gate')}</span><span>→ {t('workflows.map.forward')}</span><span>⇠ {t('workflows.map.back')}</span></div>{dense.map((scope) => <p key={scope}>{t('workflows.map.showing', { name: activeIn(scope)?.name ?? '' })}</p>)}{overflow && <p class="muted">{t('workflows.map.scroll')}</p>}</div>
    <div class="wfb-map-scroll" ref={host} role="region" aria-label={t('workflows.map.description')} tabindex={0}>
      <div class="wfb-map-size" style={{ width: chartWidth * zoom + 'px', height: cursor * zoom + 'px' }}>
      <div ref={chart} class="wfb-map-chart" style={{ width: chartWidth + 'px', height: cursor + 'px', transform: `scale(${zoom})`, transformOrigin: 'top left' }} onPointerMove={(e) => { if (drag) { const r = e.currentTarget.getBoundingClientRect(); setDrag({ ...drag, x: (e.clientX - r.left) / zoom, y: (e.clientY - r.top) / zoom }); } }} onPointerUp={(e) => { if (!drag) return; const target = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>('[data-phase]')?.dataset.phase; setDrag(null); if (target && target !== drag.from) connect(drag.from + '|', target + '|'); }} onPointerCancel={() => setDrag(null)} onKeyDown={(e) => { if (e.key === 'Escape') setDrag(null); }}>
        <svg viewBox={`0 0 ${chartWidth} ${cursor}`} class="wfb-map-svg" aria-hidden="true">
          <defs><marker id="wfb-arrow" markerWidth="6" markerHeight="6" refX="5" refY="3" orient="auto"><path d="M 0 0 L 6 3 L 0 6 z" fill="context-stroke" /></marker></defs>
          {routes.map((r) => { const i = draft.moves.indexOf(r.m); return <g key={i} opacity={opacity(r.m)} class={'wfb-map-edge' + (selectedTransition === i ? ' wfb-map-selected' : '') + (focusedTransition === i ? ' wfb-map-focused' : '') + (issue(r.m) ? ' wfb-map-problem' : '')}>
            <path class="wfb-map-route" data-move={i} data-from={r.m.fromPhaseId} data-kind={r.kind} data-track={r.track} d={pathOf(r)} fill="none" stroke="currentColor" stroke-dasharray={back(draft, r.m) ? '4 4' : undefined} marker-end="url(#wfb-arrow)" />
          </g>; })}
          {routes.map((r) => { const i = draft.moves.indexOf(r.m); return <g key={i} data-move={i} class={'wfb-map-annotation' + (issue(r.m) ? ' wfb-map-problem' : '')} opacity={opacity(r.m)}>
            <rect x={r.x} y={r.y - labelH / 2} width={r.width} height={labelH} fill="var(--color-bg)" />
            {r.label && <text x={r.x + markWidth(r.m) + unit} y={r.y} dominant-baseline="middle" class="wfb-map-edge-label">{r.label}</text>}
            <g transform={`translate(${r.x + unit},${r.y - icon / 2})`}><Icon name={actorIcon(r.m)} size={icon} />{r.m.gate && <g transform={`translate(${icon + unit},0)`}><Icon name="lock" size={icon} /></g>}</g>
          </g>; })}
          {drag && <path class="wfb-map-drag" d={`M ${points.get(drag.from)!.x + nodeW} ${points.get(drag.from)!.y + bands.find((b) => b.scope === phases.get(drag.from)!.scope)!.nodeH / 2} L ${drag.x} ${drag.y}`} fill="none" stroke="var(--color-focus)" stroke-dasharray="4 4" />}
        </svg>
        {bands.map((band) => <div key={band.scope} class="wfb-map-band" style={{ top: band.top + 'px' }}><h2>{band.scope === wf.PhaseScope.PROJECT ? t('workflows.phase.project') : t('workflows.phase.sprint')}</h2></div>)}
        {bands.map((band) => { const first = peers(band.scope)[0], point = first && points.get(first.id); return point && <div key={band.scope} class="wfb-map-start" style={{ left: pad + 'px', top: point.y + band.nodeH / 2 - icon + 'px', width: startW + 'px' }}><span>{t('workflows.map.start')}</span><span aria-hidden="true">→</span></div>; })}
        {bands.filter((band) => band.scope === wf.PhaseScope.SPRINT).map((band) => <span key={band.scope} class="wfb-map-repeat" style={{ top: band.bottom - pitch + 'px', left: pad + startW + 'px' }}>{repeat(band.scope) ? '↶ ' + t('workflows.map.next_sprint') : t('workflows.map.repeats')}</span>)}
        {draft.phases.map((p) => { const point = points.get(p.id)!, band = bands.find((b) => b.scope === p.scope)!; return <div key={p.id} onFocusCapture={() => setFocused(p.id)} onBlurCapture={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setFocused(null); }}>
          <div class="wfb-map-node-wrap" data-phase={p.id} style={{ left: point.x + 'px', top: point.y + 'px', width: nodeW + 'px', height: band.nodeH + 'px' }}>
          <button type="button" class={'wfb-map-node' + (phaseIssue(p.id) ? ' wfb-map-problem' : '')} data-phase={p.id} aria-current={p.id === selected ? 'true' : undefined} style={{ '--wfb-lane': laneColor(p.lane) }} onMouseEnter={() => hover(p.id)} onMouseLeave={() => hover(null)} onFocus={() => hover(p.id)} onBlur={() => hover(null)} onClick={() => select(p.id)}>
            <b>{phaseIssue(p.id) && <Icon name="triangle-alert" size={12} />}{p.name}</b><small class="wfb-map-lane">{t('workflows.phase.lane')}: {laneName(p.lane)}</small><small class="wfb-map-doer" title={p.blocks.map((b) => roleName(b.role)).join(' → ')}>{p.blocks.length ? p.blocks.map((b) => roleName(b.role)).join(' → ') : t('workflows.phase.doer')}</small><InstructionLine text={p.steps} />
          </button>
          {!readOnly && <span role="presentation" class="wfb-connect-handle" title={t('workflows.map.connect', { name: p.name })} onPointerDown={(e) => { if (e.button !== 0) return; e.preventDefault(); e.currentTarget.setPointerCapture(e.pointerId); const r = chart.current!.getBoundingClientRect(); setDrag({ from: p.id, x: (e.clientX - r.left) / zoom, y: (e.clientY - r.top) / zoom }); }}><Icon name="plus" size={12} /></span>}
          </div>
          {routes.filter((r) => r.m.fromPhaseId === p.id).map((r) => { const i = draft.moves.indexOf(r.m); return <svg key={i} class="wfb-map-hit-layer" viewBox={`0 0 ${chartWidth} ${cursor}`}><path class="wfb-map-hit-path" d={pathOf(r)} fill="none" aria-hidden="true" onClick={() => selectTransition(i)} /><g role="button" tabindex={0} aria-label={nameOf(r.m)} aria-pressed={selectedTransition === i} data-transition={i} class={'wfb-map-hit' + (issue(r.m) ? ' wfb-map-problem' : '')} onFocus={() => setFocusedTransition(i)} onBlur={() => setFocusedTransition(null)} onClick={() => selectTransition(i)} onKeyDown={(e) => pick(e, () => selectTransition(i))}><title>{nameOf(r.m)}</title><rect x={r.x} y={r.y - labelH} width={r.width} height={labelH * 2} class="wfb-map-label-hit" /></g></svg>; })}
        </div>; })}
      </div>
      </div>
    </div>
  </div>;
}
