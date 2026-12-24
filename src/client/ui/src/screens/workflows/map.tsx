import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { Empty } from '../../ui';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import type { NextStepRequest } from './next-step';
import { back, gateName, laneName, laneColor, lanes, roleName, sideName, type Problem, type Select } from './shared';

type Point = { x: number; y: number };
type Box = { x: number; y: number; width: number; height: number };
type Band = { scope: wf.PhaseScope; left: number; top: number; bottom: number; width: number; nodeH: number; nodeX: number };
type Route = { m: wf.WorkflowMove; kind: 'direct' | 'arc' | 'cross'; track: number; points: Point[]; label: string; x: number; y: number; width: number };

export function WorkflowMap({ draft, selected, selectedTransition, select, selectTransition, problems, labels, zoom, setZoom, fitKey, add, dropOnPhase, ghost, readOnly }: { draft: wf.Workflow; selected: string; selectedTransition: number | null; select: Select; selectTransition: (index: number) => void; problems: Problem[]; labels: boolean; zoom: number; setZoom: (zoom: number) => void; fitKey: number; add: (request: NextStepRequest) => void; dropOnPhase: (request: NextStepRequest, target: string) => void; ghost: NextStepRequest | null; readOnly: boolean }) {
  const [focusedTransition, setFocusedTransition] = useState<number | null>(null);
  const [focused, setFocused] = useState<string | null>(null);
  const [hovered, hover] = useState<string | null>(null);
  const host = useRef<HTMLDivElement>(null);
  const chart = useRef<HTMLDivElement>(null);
  const [drag, setDrag] = useState<{ from: string; x: number; y: number; startX: number; startY: number; moved: boolean; target: string; trigger: HTMLButtonElement } | null>(null);
  const suppressClick = useRef(false);
  const fitting = useRef(true), fittedZoom = useRef(zoom);
  const phaseCount = useRef(draft.phases.length);
  const layoutMode = useRef({ paneWidth: -1, fitKey: -1, stacked: false });
  const [paneWidth, setPaneWidth] = useState(0);
  // Toolbar zoom leaves Fit; Fit and opening the diagram resume automatic sizing.
  useLayoutEffect(() => { if (zoom !== fittedZoom.current) fitting.current = false; }, [zoom]);
  // An addition preserves the current view. Selection reveals the new node if needed.
  useLayoutEffect(() => {
    if (phaseCount.current !== draft.phases.length) fitting.current = false;
    phaseCount.current = draft.phases.length;
  }, [draft.phases.length]);
  useLayoutEffect(() => {
    fitting.current = true;
    const pane = host.current, content = chart.current;
    if (!pane || !content) return;
    const fit = () => {
      setPaneWidth(pane.clientWidth);
      if (!fitting.current) return;
      const next = content.dataset.stacked === 'true' ? 1 : Math.max(.7, Math.min(1, (pane.clientWidth - 8) / content.offsetWidth, (pane.clientHeight - 8) / content.offsetHeight));
      fittedZoom.current = next; setZoom(next); pane.scrollTo(0, 0);
    };
    let frame = 0;
    fit(); const observer = new ResizeObserver(() => { cancelAnimationFrame(frame); frame = requestAnimationFrame(fit); });
    observer.observe(pane); observer.observe(content);
    return () => { cancelAnimationFrame(frame); observer.disconnect(); };
  }, [fitKey]);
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
  useLayoutEffect(() => {
    const pane = host.current; if (!pane) return;
    const reveal = () => pane.querySelector<HTMLElement | SVGElement>('.wfb-map-node[aria-current="true"], .wfb-map-hit[aria-pressed="true"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    reveal();
    // The dirty header and overflow caption can resize the pane after selection.
    const observer = new ResizeObserver(reveal); observer.observe(pane);
    return () => observer.disconnect();
  }, [selected, selectedTransition]);
  if (!draft.phases.length) return <Empty title={t('workflows.phase.none')} />;
  const css = getComputedStyle(document.documentElement);
  const size = (token: string) => parseFloat(css.getPropertyValue(token));
  const unit = size('--space-1'), pitch = size('--space-4'), pad = size('--space-4');
  const nodeW = size('--space-10') * 4 - unit * 2, startH = size('--space-10');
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
  const dense = scopes.filter((scope) => allMoves.filter((m) => !cross(m) && back(draft, m) && phases.get(m.fromPhaseId)!.scope === scope).length > 8);
  const active = hovered ?? focused ?? (selectedTransition !== null ? draft.moves[selectedTransition]?.fromPhaseId : selected);
  const moves = allMoves;
  const shortLabel = (label: string) => [...label].length > 16 ? [...label].slice(0, 15).join('').trimEnd() + '…' : label;
  const shownLabel = (m: wf.WorkflowMove) => { if (!labels) return ''; const row = peers(wf.PhaseScope.SPRINT); const repeat = m.fromPhaseId === row.at(-1)?.id && m.toPhaseId === row[0]?.id; return shortLabel(repeat ? t('workflows.map.next_sprint') + ' · ' + m.label : m.label); };
  const visibleWidth = (m: wf.WorkflowMove) => labelWidth(m, shownLabel(m));
  const points = new Map<string, Point>();
  const tracks = new Map<wf.WorkflowMove, number>();
  const crossMoves = moves.filter(cross);
  const orderedArcs = (scope: wf.PhaseScope, backward: boolean) => moves.filter((m) => !cross(m) && !direct(m) && phases.get(m.fromPhaseId)!.scope === scope && back(draft, m) === backward).sort((a, b) => span(a) - span(b));
  canvas.font = `${size('--text-sm')}px ${css.getPropertyValue('--font-body')}`;
  const lines = (name: string) => {
    let count = 1, current = '';
    const limit = nodeW - unit * 6;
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
  const heights = new Map(scopes.map((scope) => [scope, Math.max(size('--space-7') * 2, ...peers(scope).map((p) => (lines(p.name) + 1) * size('--text-sm') * size('--leading-body') + unit * 4))]));
  canvas.font = `${size('--text-xs')}px ${css.getPropertyValue('--font-body')}`;
  const bandSizes = scopes.filter((scope) => peers(scope).length).map((scope) => {
    const backwards = orderedArcs(scope, true), forwards = orderedArcs(scope, false);
    const adjacent = moves.filter((m) => direct(m) && phases.get(m.fromPhaseId)!.scope === scope);
    const parallel = Math.max(1, ...adjacent.map((m) => adjacent.filter((n) => n.fromPhaseId === m.fromPhaseId).length));
    const gaps = peers(scope).slice(0, -1).map((p) => Math.max(size('--space-10'), (adjacent.filter((m) => m.fromPhaseId === p.id).length + 1) * (labelH + unit)));
    const left = backwards.length ? Math.max(...backwards.map(visibleWidth)) + (backwards.length + 1) * pitch : pad;
    const right = Math.max(pad, ...adjacent.map((m) => visibleWidth(m) - nodeW / 2 + unit * 2), ...forwards.map((m, i) => (i + 1) * pitch + visibleWidth(m) + unit));
    const height = captionH + startH + peers(scope).length * heights.get(scope)! + gaps.reduce((sum, gap) => sum + gap, 0) + captionH + pad;
    return { scope, left, width: left + nodeW + right + pad, height, gaps, parallel, adjacent, backwards, forwards };
  });
  const naturalWidth = bandSizes.reduce((total, band) => total + band.width, 0) + Math.max(0, bandSizes.length - 1) * pad;
  // Narrow panes keep their text at 100 percent and scroll through one column at a time.
  // Draft edits retain their current layout. Fit or a pane resize may change it.
  if (layoutMode.current.paneWidth !== paneWidth || layoutMode.current.fitKey !== fitKey) {
    layoutMode.current = { paneWidth, fitKey, stacked: paneWidth > 0 && naturalWidth * .7 > paneWidth - unit * 2 };
  }
  const stacked = layoutMode.current.stacked;
  const bands: Band[] = [];
  let cursorX = 0, cursorY = 0;
  for (const layout of bandSizes) {
    const { scope, height, gaps } = layout, row = peers(scope), nodeH = heights.get(scope)!;
    const inset = stacked ? Math.max(pad, ...layout.backwards.map((m) => visibleWidth(m) + pad + unit), (layout.backwards.length + 1) * pitch) : layout.left;
    const right = Math.max(pad, ...layout.adjacent.map((m) => visibleWidth(m) + (layout.parallel + 1) * pitch - nodeW), ...layout.forwards.map((m, i) => (i + 1) * pitch + visibleWidth(m) + unit));
    const width = stacked ? inset + nodeW + right + pad : layout.width;
    const left = stacked ? 0 : cursorX, top = stacked ? cursorY : 0, nodeX = left + inset;
    let rowY = top + captionH + startH;
    row.forEach((p, i) => { points.set(p.id, { x: nodeX, y: rowY }); rowY += nodeH + (gaps[i] ?? 0); });
    orderedArcs(scope, true).forEach((m, i) => tracks.set(m, nodeX - (i + 1) * pitch));
    orderedArcs(scope, false).forEach((m, i) => tracks.set(m, nodeX + nodeW + (i + 1) * pitch));
    bands.push({ scope, left, top, bottom: top + height, width, nodeH, nodeX });
    cursorX += width + pad; cursorY += height + pad;
  }
  const width = stacked ? Math.max(...bands.map((b) => b.width)) : naturalWidth;
  const cursor = Math.max(...bands.map((b) => b.bottom));
  const routes: Route[] = moves.map((m) => {
    const a = points.get(m.fromPhaseId)!, b = points.get(m.toPhaseId)!;
    const band = bands.find((s) => s.scope === phases.get(m.fromPhaseId)!.scope)!;
    const label = shownLabel(m), width = visibleWidth(m);
    if (cross(m)) {
      // Cross-column connectors retain the source height and name their destination.
      const target = bands.find((s) => s.scope === phases.get(m.toPhaseId)!.scope)!;
      const right = band.left < target.left || stacked;
      const pair = crossMoves.filter((n) => n.fromPhaseId === m.fromPhaseId);
      const y = a.y + band.nodeH * (pair.indexOf(m) + 1) / (pair.length + 1);
      const start = a.x + (right ? nodeW : 0);
      const end = stacked ? start + width + pad * 2 : target.nodeX + (right ? 0 : nodeW);
      return { m, kind: 'cross', track: y, points: [{ x: start, y }, { x: end, y }], label, x: Math.min(start, end) + unit, y, width };
    }
    if (direct(m)) {
      const pair = moves.filter((n) => direct(n) && n.fromPhaseId === m.fromPhaseId && n.toPhaseId === m.toPhaseId);
      const slot = pair.indexOf(m), x = stacked ? a.x + (slot + 1) * pitch : a.x + nodeW / 2 + (slot - (pair.length - 1) / 2) * pitch;
      const y = a.y + band.nodeH + (b.y - a.y - band.nodeH) * (slot + 1) / (pair.length + 1);
      return { m, kind: 'direct', track: x, points: [{ x, y: a.y + band.nodeH }, { x, y: b.y }], label, x: stacked ? a.x + (pair.length + 1) * pitch : a.x + nodeW / 2 + pair.length * pitch / 2 + unit, y, width };
    }
    const backward = back(draft, m), track = tracks.get(m)!;
    // Every arrival and departure has its own port on the column's side edge.
    const port = (id: string, source: boolean) => {
      const attached = moves.flatMap((n) => {
        if (direct(n) || cross(n) || back(draft, n) !== backward) return [];
        return [...(n.fromPhaseId === id ? [{ move: n, source: true }] : []), ...(n.toPhaseId === id ? [{ move: n, source: false }] : [])];
      }).sort((c, d) => Number(c.source) - Number(d.source) || (span(c.move) - span(d.move)) * (backward === c.source ? 1 : -1) || draft.moves.indexOf(c.move) - draft.moves.indexOf(d.move));
      const slot = attached.findIndex((n) => n.move === m && n.source === source);
      return points.get(id)!.y + unit * 2 + (slot + 1) / (attached.length + 1) * (band.nodeH - unit * 4);
    };
    const sourceY = port(m.fromPhaseId, true), targetY = port(m.toPhaseId, false), x = a.x + (backward ? 0 : nodeW);
    return { m, kind: 'arc', track, points: [{ x, y: sourceY }, { x: track, y: sourceY }, { x: track, y: targetY }, { x, y: targetY }], label, x: backward ? (stacked ? band.left + pad : track - width - unit) : track + unit, y: (sourceY + targetY) / 2, width };
  });
  // Keep the labels near the middle of their run, spreading coincident midpoints
  // by one line. Their full labels remain in the keyboard name and tooltip.
  const annotations: Route[] = [];
  const intersects = (a: Box, b: Box) => a.x < b.x + b.width + unit && a.x + a.width + unit > b.x && a.y < b.y + b.height + unit && a.y + a.height + unit > b.y;
  const labelBox = (r: Route): Box => ({ x: r.x, y: r.y - labelH / 2, width: r.width, height: labelH });
  const occupied: Box[] = [];
  // Use the same collision space for every insertion target, across both columns.
  // The target sits beside its own run, opposite the label, near the midpoint.
  const inserts = new Map<Route, Point>();
  const targetSize = size('--space-7') / zoom, radius = targetSize / 2;
  const obstacles: Box[] = routes.flatMap((r) => r.points.slice(1).map((b, i) => {
    const a = r.points[i]!;
    return { x: Math.min(a.x, b.x) - unit / 2, y: Math.min(a.y, b.y) - unit / 2, width: Math.abs(b.x - a.x) + unit, height: Math.abs(b.y - a.y) + unit };
  }));
  // Include arrowheads, nodes, and their bottom plus targets, even when not hovered.
  for (const r of routes) {
    const end = r.points.at(-1)!;
    obstacles.push({ x: end.x - icon, y: end.y - icon, width: icon * 2, height: icon * 2 });
  }
  for (const p of draft.phases) {
    const point = points.get(p.id)!, band = bands.find((b) => b.scope === p.scope)!;
    obstacles.push({ ...point, width: nodeW, height: band.nodeH });
    obstacles.push({ x: point.x + nodeW / 2 - radius, y: point.y + band.nodeH - radius, width: targetSize, height: targetSize });
  }
  for (const r of routes.filter((route) => route.kind === 'direct')) {
    const a = r.points[0]!, b = r.points[1]!;
    const middle = (a.y + b.y) / 2;
    let point = { x: a.x - radius - unit * 2, y: middle };
    const box = (): Box => ({ x: point.x - radius, y: point.y - radius, width: targetSize, height: targetSize });
    // Keep the vertical midpoint while moving outward through occupied tracks.
    while ([...occupied, ...obstacles].some((other) => intersects(box(), other))) point = { ...point, x: point.x - pitch };
    inserts.set(r, point); occupied.push(box());
  }
  for (const route of [...routes].sort((a, b) => Number(a.kind === 'arc') - Number(b.kind === 'arc') || a.y - b.y)) {
    const ideal = route.y;
    const fits = (y: number) => !occupied.some((box) => intersects(labelBox({ ...route, y }), box));
    for (let offset = 0; !fits(route.y); offset++) route.y = ideal + (offset % 2 ? -1 : 1) * (Math.floor(offset / 2) + 1) * (labelH + unit);
    annotations.push(route); occupied.push(labelBox(route));
  }
  // Mask crossings in the path geometry as well as behind the labels. This keeps
  // adjacent tracks from appearing through another transition's annotation.
  const pathOf = (route: Route) => {
    let path = `M ${route.points[0]!.x} ${route.points[0]!.y}`;
    for (let i = 1; i < route.points.length; i++) {
      const a = route.points[i - 1]!, b = route.points[i]!;
      const vertical = a.x === b.x, start = vertical ? a.y : a.x, end = vertical ? b.y : b.x;
      const direction = end > start ? 1 : -1;
      const cuts = annotations.filter((r) => vertical ? a.x > r.x - unit / 2 && a.x < r.x + r.width + unit / 2 : a.y > r.y - labelH / 2 - unit / 2 && a.y < r.y + labelH / 2 + unit / 2).map((r) => vertical ? [r.y - labelH / 2 - unit / 2, r.y + labelH / 2 + unit / 2] : [r.x - unit / 2, r.x + r.width + unit / 2]).filter(([lo, hi]) => hi! > Math.min(start, end) && lo! < Math.max(start, end)).sort((c, d) => c[0]! - d[0]!);
      const merged: number[][] = [];
      for (const cut of cuts) {
        const last = merged.at(-1);
        if (last && cut[0]! <= last[1]!) last[1] = Math.max(last[1]!, cut[1]!); else merged.push([...cut]);
      }
      if (direction < 0) merged.reverse();
      for (const cut of merged) {
        const clamp = (n: number) => Math.max(Math.min(start, end), Math.min(Math.max(start, end), n));
        const enter = clamp(direction > 0 ? cut[0]! : cut[1]!);
        const leave = clamp(direction > 0 ? cut[1]! : cut[0]!);
        const point = (n: number) => vertical ? `${a.x} ${n}` : `${n} ${a.y}`;
        path += ` L ${point(enter)} M ${point(leave)}`;
      }
      path += ` L ${b.x} ${b.y}`;
    }
    return path;
  };
  const nameOf = (m: wf.WorkflowMove) => t('workflows.moves.description', {
    from: sideName(draft, m.fromPhaseId, m.fromBlockId), to: sideName(draft, m.toPhaseId, m.toBlockId), label: m.label,
    actor: m.by === wf.MoveActor.OWNER ? t('workflows.moves.owner') : t('workflows.moves.lead'), gate: m.gate ? ' · ' + gateName(m.gate) : '',
  });
  const opacity = (m: wf.WorkflowMove) => dense.includes(phases.get(m.fromPhaseId)!.scope) && back(draft, m) && m.fromPhaseId !== active && m.toPhaseId !== active ? .4 : 1;
  const chartWidth = Math.max(width, ...annotations.map((r) => r.x + r.width + pad));
  const issue = (m: wf.WorkflowMove) => problems.some((p) => p.move === draft.moves.indexOf(m));
  const phaseIssue = (id: string) => problems.some((p) => p.phase === id && p.move === undefined);
  const pick = (e: KeyboardEvent, action: () => void) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); action(); } };
  const actorIcon = (m: wf.WorkflowMove) => m.by === wf.MoveActor.OWNER ? 'user' : 'bot';

  return <div class="wfb-map">
    <div class="wfb-map-key"><div class="wfb-map-legend"><span><Icon name="user" size={icon} />{t('workflows.moves.owner')}</span><span><Icon name="bot" size={icon} />{t('workflows.moves.lead')}</span><span><Icon name="lock" size={icon} />{t('workflows.moves.gate')}</span><span>↓ {t('workflows.map.forward')}</span><span>⇡ {t('workflows.map.back')}</span></div><div class="wfb-map-legend wfb-map-lane-key" aria-label={t('workflows.map.lanes')}>{lanes.map((lane) => <span key={lane}><i style={{ background: laneColor(lane) }} />{laneName(lane)}</span>)}</div>{dense.length > 0 && <p>{t('workflows.map.dense')}</p>}{overflow && <p class="muted">{t('workflows.map.scroll')}</p>}</div>
    <div class="wfb-map-scroll" ref={host} role="region" aria-label={t('workflows.map.description')} tabindex={0}>
      <div class="wfb-map-size" style={{ width: chartWidth * zoom + 'px', height: cursor * zoom + 'px' }}>
      <div ref={chart} class="wfb-map-chart" data-stacked={String(stacked)} style={{ width: chartWidth + 'px', height: cursor + 'px', transform: `scale(${zoom})`, transformOrigin: 'top left', '--wfb-zoom': zoom }} onPointerMove={(e) => {
        if (!drag) return; const r = e.currentTarget.getBoundingClientRect();
        const target = document.elementFromPoint(e.clientX, e.clientY)?.closest<HTMLElement>('.wfb-map-node')?.dataset.phase ?? '';
        setDrag({ ...drag, x: (e.clientX - r.left) / zoom, y: (e.clientY - r.top) / zoom, moved: drag.moved || Math.hypot(e.clientX - drag.startX, e.clientY - drag.startY) >= 6, target: target === drag.from ? '' : target });
      }} onPointerUp={(e) => {
        if (!drag) return; setDrag(null); if (!drag.moved) return;
        suppressClick.current = true;
        const source = phases.get(drag.from)!;
        const request: NextStepRequest = { source: drag.from, scope: source.scope, trigger: drag.trigger, anchor: { left: e.clientX, right: e.clientX, top: e.clientY, bottom: e.clientY } };
        if (drag.target) dropOnPhase(request, drag.target);
        else add({ ...request, ghost: { x: drag.x, y: drag.y } });
      }} onPointerCancel={() => { setDrag(null); suppressClick.current = true; }} onKeyDown={(e) => { if (e.key === 'Escape') { setDrag(null); suppressClick.current = true; } }}>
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
          {(drag?.moved || ghost?.ghost) && (() => {
            const source = drag?.moved ? drag.from : ghost!.source, point = points.get(source)!;
            const band = bands.find((b) => b.scope === phases.get(source)!.scope)!;
            const end = drag?.moved ? drag : ghost!.ghost!;
            return <path class="wfb-map-drag" d={`M ${point.x + nodeW / 2} ${point.y + band.nodeH} L ${end.x} ${end.y}`} fill="none" stroke="var(--color-focus)" stroke-dasharray="4 4" />;
          })()}

        </svg>
        {bands.map((band) => <div key={band.scope} class="wfb-map-band" style={{ top: band.top + 'px', left: band.nodeX + 'px', width: nodeW + 'px' }}><h2>{band.scope === wf.PhaseScope.PROJECT ? t('workflows.phase.project') : t('workflows.phase.sprint')}</h2></div>)}
        {bands.map((band) => { const first = peers(band.scope)[0], point = first && points.get(first.id); return point && <div key={band.scope} class="wfb-map-start" style={{ left: point.x + nodeW / 2 - size('--space-4') + 'px', top: band.top + captionH + 'px', height: startH + 'px' }}><span>{t('workflows.map.start')}</span><span aria-hidden="true">↓</span></div>; })}
        {bands.filter((band) => band.scope === wf.PhaseScope.SPRINT).map((band) => <span key={band.scope} class="wfb-map-repeat" style={{ top: band.bottom - captionH - pad + 'px', left: band.nodeX + 'px' }}>{t('workflows.map.repeats')}</span>)}
        {draft.phases.map((p) => { const point = points.get(p.id)!, band = bands.find((b) => b.scope === p.scope)!;
          const doer = p.blocks.length ? p.blocks.map((b) => roleName(b.role)).join(' → ') : t('workflows.phase.doer');
          const count = [p.steps, ...p.blocks.map((b) => b.steps)].reduce((total, text) => total + text.split(/\r?\n/).filter((line) => line.trim()).length, 0);
          const stepCount = t(count ? 'workflows.phase.step_count' : 'workflows.phase.no_steps', { count });
          const summary = doer + ' · ' + stepCount;
          const accessibleName = `${p.name} ${summary} · ${laneName(p.lane)}`;
          return <div key={p.id} onFocusCapture={() => setFocused(p.id)} onBlurCapture={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setFocused(null); }}>
          <div class="wfb-map-node-wrap" data-phase={p.id} style={{ left: point.x + 'px', top: point.y + 'px', width: nodeW + 'px', height: band.nodeH + 'px' }}>
          <button type="button" class={'wfb-map-node' + (phaseIssue(p.id) ? ' wfb-map-problem' : '') + (drag?.moved && drag.target === p.id ? ' wfb-map-drop-target' : '')} data-phase={p.id} aria-label={accessibleName} title={accessibleName} aria-current={p.id === selected ? 'true' : undefined} style={{ '--wfb-lane': laneColor(p.lane) }} onMouseEnter={() => hover(p.id)} onMouseLeave={() => hover(null)} onFocus={() => hover(p.id)} onBlur={() => hover(null)} onClick={() => select(p.id)}>
            <b>{phaseIssue(p.id) && <Icon name="triangle-alert" size={12} />}{p.name}</b>{' '}<small class={count ? 'wfb-map-summary muted' : 'wfb-map-summary wfb-warn'} title={summary}><span class="wfb-map-doer">{doer}</span><span>· {stepCount}</span></small>
          </button>
          {!readOnly && <button type="button" class="wfb-connect-handle" data-after={p.id} aria-label={t('workflows.next.add_after', { name: p.name })} title={t('workflows.next.add_after', { name: p.name })} onClick={(e) => { if (suppressClick.current) { suppressClick.current = false; return; } add({ source: p.id, scope: p.scope, anchor: e.currentTarget.getBoundingClientRect(), trigger: e.currentTarget }); }} onPointerDown={(e) => { if (e.button !== 0) return; suppressClick.current = false; e.currentTarget.focus({ preventScroll: true }); e.currentTarget.setPointerCapture(e.pointerId); const r = chart.current!.getBoundingClientRect(); setDrag({ from: p.id, x: (e.clientX - r.left) / zoom, y: (e.clientY - r.top) / zoom, startX: e.clientX, startY: e.clientY, moved: false, target: '', trigger: e.currentTarget }); }}><Icon name="plus" size={12} /></button>}

          </div>
          {routes.filter((r) => r.m.fromPhaseId === p.id).map((r) => { const i = draft.moves.indexOf(r.m); return <svg key={i} class="wfb-map-hit-layer" viewBox={`0 0 ${chartWidth} ${cursor}`}><path class="wfb-map-hit-path" d={pathOf(r)} fill="none" aria-hidden="true" onClick={() => selectTransition(i)} /><g role="button" tabindex={0} aria-label={nameOf(r.m)} aria-pressed={selectedTransition === i} data-transition={i} class={'wfb-map-hit' + (issue(r.m) ? ' wfb-map-problem' : '')} onFocus={(e) => { setFocusedTransition(i); e.currentTarget.scrollIntoView({ block: 'nearest', inline: 'nearest' }); }} onBlur={() => setFocusedTransition(null)} onClick={() => selectTransition(i)} onKeyDown={(e) => pick(e, () => selectTransition(i))}><title>{nameOf(r.m)}</title><rect x={r.x} y={r.y - labelH} width={r.width} height={labelH * 2} class="wfb-map-label-hit" /></g></svg>; })}
          {!readOnly && routes.filter((r) => r.m.fromPhaseId === p.id && r.kind === 'direct').map((r) => { const i = draft.moves.indexOf(r.m), point = inserts.get(r)!; return <button key={'insert-' + i} type="button" class="wfb-insert-handle" data-insert={i} aria-label={t('workflows.next.insert', { from: p.name, to: phases.get(r.m.toPhaseId)!.name })} title={t('workflows.next.insert', { from: p.name, to: phases.get(r.m.toPhaseId)!.name })} style={{ left: point.x + 'px', top: point.y + 'px' }} onClick={(e) => add({ source: p.id, scope: p.scope, insert: i, anchor: e.currentTarget.getBoundingClientRect(), trigger: e.currentTarget })}><Icon name="plus" size={12} /></button>; })}
        </div>; })}
        {(ghost?.ghost || (drag?.moved && !drag.target)) && (() => { const point = ghost?.ghost ?? drag!; return <div class="wfb-ghost-node" aria-hidden="true" style={{ left: Math.min(chartWidth - nodeW, Math.max(0, point.x - nodeW / 2)) + 'px', top: Math.min(cursor - startH, Math.max(0, point.y)) + 'px', width: nodeW + 'px' }}>{t('workflows.next.ghost')}</div>; })()}
      </div>
      </div>
    </div>
  </div>;
}
