import { useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { Empty } from '../../ui';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { back, laneName, lanes, type Select } from './shared';

export function WorkflowMap({ draft, selected, select }: { draft: wf.Workflow; selected: string; select: Select }) {
  const [hovered, hover] = useState<string | null>(null);
  if (!draft.phases.length) return <Empty title={t('workflows.phase.none')} />;
  const css = getComputedStyle(document.documentElement);
  const size = (token: string) => parseFloat(css.getPropertyValue(token));
  const unit = size('--space-1'), left = size('--space-12'), nodeW = size('--space-12') * 4;
  const line = size('--text-xs') * size('--leading-body');
  const moves = draft.moves.filter((m) => draft.phases.some((p) => p.id === m.fromPhaseId) && draft.phases.some((p) => p.id === m.toPhaseId));
  // Bound every label to its column. Its full height determines the track spacing.
  const canvas = document.createElement('canvas').getContext('2d')!;
  canvas.font = `${size('--text-xs')}px ${css.getPropertyValue('--font-body')}`;
  const labels = new Map(moves.map((m) => {
    const lines: string[] = []; let current = '';
    for (const word of m.label.split(/\s+/)) {
      const next = current ? current + ' ' + word : word;
      if (current && canvas.measureText(next).width > nodeW - unit * 8) { lines.push(current); current = word; } else current = next;
    }
    if (current) lines.push(current);
    return [m, lines.length ? lines : ['']];
  }));
  const pitch = Math.max(size('--space-6'), ...[...labels.values()].map((lines) => lines.length * line + unit * 4));
  const nodeH = Math.max(size('--space-8'), ...draft.phases.map((p) => Math.ceil(p.name.length / 24) * line + unit * 2 + (p.blocks.length ? line : 0)));
  const peersOf = (p: wf.WorkflowPhase) => draft.phases.filter((other) => other.scope === p.scope && other.lane === p.lane);
  const direct = (m: wf.WorkflowMove) => {
    const a = draft.phases.find((p) => p.id === m.fromPhaseId)!, b = draft.phases.find((p) => p.id === m.toPhaseId)!;
    const peers = peersOf(a);
    return a.scope === b.scope && a.lane === b.lane && Math.abs(peers.indexOf(a) - peers.indexOf(b)) === 1;
  };
  // Every endpoint has a separate lane, at least one spacing unit from its neighbour.
  const degree = Math.max(1, ...draft.phases.flatMap((p) => [moves.filter((m) => !direct(m) && m.fromPhaseId === p.id).length, moves.filter((m) => !direct(m) && m.toPhaseId === p.id).length]));
  const gutter = unit * (degree * 2 + 4), column = nodeW + gutter;
  const width = left * 2 + column * lanes.length;
  const points = new Map<string, { x: number; y: number }>();
  const tracks = new Map<wf.WorkflowMove, number>();
  const bands: { scope: wf.PhaseScope; top: number; bottom: number }[] = [];
  let cursor = pitch;
  for (const scope of [wf.PhaseScope.PROJECT, wf.PhaseScope.SPRINT]) {
    const phases = draft.phases.filter((p) => p.scope === scope);
    const outgoing = moves.filter((m) => phases.some((p) => p.id === m.fromPhaseId) && !direct(m));
    const forward = outgoing.filter((m) => !back(draft, m)), backward = outgoing.filter((m) => back(draft, m));
    const top = cursor + size('--space-6');
    const start = top + pitch * (forward.length + 1);
    let end = start + nodeH;
    for (const lane of lanes) {
      const peers = phases.filter((p) => p.lane === lane);
      let y = start;
      peers.forEach((p, i) => {
        points.set(p.id, { x: left + lanes.indexOf(lane) * column, y });
        end = Math.max(end, y + nodeH);
        const next = peers[i + 1];
        const between = moves.filter((m) => next && direct(m) && [p.id, next.id].includes(m.fromPhaseId) && [p.id, next.id].includes(m.toPhaseId));
        between.forEach((m, j) => tracks.set(m, y + nodeH + pitch * (j + 1)));
        y += nodeH + pitch * (between.length + 1);
      });
    }
    forward.forEach((m, i) => tracks.set(m, top + pitch * (i + 1)));
    backward.forEach((m, i) => tracks.set(m, end + pitch * (i + 1)));
    const bottom = end + pitch * (backward.length + 1);
    bands.push({ scope, top, bottom }); cursor = bottom + pitch;
  }
  const height = cursor;
  const routes = moves.map((m) => {
    const a = points.get(m.fromPhaseId)!, b = points.get(m.toPhaseId)!;
    const track = tracks.get(m)!;
    if (direct(m)) {
      const pair = moves.filter((edge) => direct(edge) && [m.fromPhaseId, m.toPhaseId].includes(edge.fromPhaseId) && [m.fromPhaseId, m.toPhaseId].includes(edge.toPhaseId));
      const x = a.x + nodeW / 2 + (pair.indexOf(m) - (pair.length - 1) / 2) * unit * 4;
      const ay = a.y < b.y ? a.y + nodeH : a.y, by = a.y < b.y ? b.y : b.y + nodeH;
      return { m, track, middle: a.x + nodeW / 2, markX: x, path: `M ${x} ${ay} V ${by}`, direct: true };
    }
    const outgoing = moves.filter((edge) => !direct(edge) && edge.fromPhaseId === m.fromPhaseId);
    const incoming = moves.filter((edge) => !direct(edge) && edge.toPhaseId === m.toPhaseId);
    const sourceX = a.x + nodeW + unit * (outgoing.indexOf(m) + 2);
    const targetX = b.x - unit * (incoming.indexOf(m) + 2);
    const ax = a.x + nodeW, ay = a.y + nodeH * (outgoing.indexOf(m) + 1) / (outgoing.length + 1);
    const bx = b.x, by = b.y + nodeH * (incoming.indexOf(m) + 1) / (incoming.length + 1);
    return { m, track, middle: (sourceX + targetX) / 2, markX: (sourceX + targetX) / 2, path: `M ${ax} ${ay} H ${sourceX} V ${track} H ${targetX} V ${by} H ${bx}`, direct: false };
  });
  const legend = <div class="wfb-map-legend"><span>→ {t('workflows.map.forward')}</span><span>↶ {t('workflows.map.back')}</span><span class="wfb-health wfb-warn"><Icon name="user" size={14} />{t('workflows.moves.owner')}</span><span class="wfb-health"><Icon name="lock" size={14} />{t('workflows.moves.gate')}</span></div>;
  return <div class="wfb-map"><div class="wfb-map-key">{legend}<p class="muted">{t('workflows.map.scroll')}</p></div><div class="wfb-map-chart" role="region" aria-label={t('workflows.editor.map')} tabindex={0} style={{ width: width + 'px', height: height + 'px' }}>
    <svg viewBox={`0 0 ${width} ${height}`} class="wfb-map-svg" role="img" aria-label={t('workflows.map.description')}>
      <defs><marker id="wfb-arrow" markerWidth="6" markerHeight="6" refX="5" refY="3" orient="auto"><path d="M 0 0 L 6 3 L 0 6 z" fill="context-stroke" /></marker></defs>
      {lanes.map((lane, i) => <g key={lane}><text x={left + i * column} y={size('--space-4')} class="wfb-map-label">{laneName(lane)}</text><line x1={left + i * column - unit * 6} y1={size('--space-6')} x2={left + i * column - unit * 6} y2={height - pitch} class="wfb-map-line" /></g>)}
      {bands.map(({ scope, top }) => <text key={scope} x={unit} y={top} class="wfb-map-label">{scope === wf.PhaseScope.PROJECT ? t('workflows.phase.project') : t('workflows.phase.sprint')}</text>)}
      {routes.map(({ m, path }, i) => <path key={i} class={'wfb-map-route' + (m.by === wf.MoveActor.OWNER ? ' wfb-map-owner' : '')} data-move={i} d={path} fill="none" stroke="currentColor" stroke-dasharray={back(draft, m) ? '4 4' : undefined} marker-end="url(#wfb-arrow)" opacity={hovered && m.fromPhaseId !== hovered && m.toPhaseId !== hovered ? .3 : 1} />)}
      {/* Labels are painted after all routes, so another endpoint can never cross their text. */}
      {routes.map(({ m, track, middle, markX, direct: straight }, i) => {
        const lines = labels.get(m)!, marks = Number(!!m.gate) + Number(m.by === wf.MoveActor.OWNER);
        const markWidth = marks * unit * 4, boxH = lines.length * line + unit * 2;
        const boxW = Math.max(...lines.map((s) => canvas.measureText(s).width)) + unit * 4 + markWidth;
        const x = straight ? markX + unit * 3 : Math.max(left, Math.min(width - left - boxW, middle - boxW / 2));
        return <g key={i} data-move={i} class={'wfb-map-annotation' + (m.by === wf.MoveActor.OWNER ? ' wfb-map-owner' : '')} opacity={hovered && m.fromPhaseId !== hovered && m.toPhaseId !== hovered ? .3 : 1}>
          <rect x={x} y={track - boxH / 2} width={boxW} height={boxH} fill="var(--color-bg)" />
          <text x={x + markWidth + unit * 2} y={track - (lines.length - 1) * line / 2} dominant-baseline="middle" class="wfb-map-edge-label">{lines.map((s, j) => <tspan key={j} x={x + markWidth + unit * 2} dy={j ? line : 0}>{s}</tspan>)}</text>
          {marks > 0 && <g transform={`translate(${straight ? markX - unit * 1.5 : x + unit},${track - unit * 1.5})`}>
            <rect width={markWidth} height={unit * 3} fill="var(--color-bg)" />
            {m.gate && <Icon name="lock" size={unit * 3} />}
            {m.by === wf.MoveActor.OWNER && <g transform={`translate(${m.gate ? unit * 4 : 0},0)`}><Icon name="user" size={unit * 3} /></g>}
          </g>}
        </g>;
      })}
    </svg>
    {draft.phases.map((p) => { const point = points.get(p.id)!; return <button key={p.id} type="button" class="wfb-map-node" aria-current={p.id === selected ? 'true' : undefined} style={{ left: point.x + 'px', top: point.y + 'px', width: nodeW + 'px', height: nodeH + 'px' }} onMouseEnter={() => hover(p.id)} onMouseLeave={() => hover(null)} onFocus={() => hover(p.id)} onBlur={() => hover(null)} onClick={() => select(p.id)}>{p.id === selected && <Icon name="check" size={12} />}{p.name}{p.blocks.length > 0 && <small class="muted">{t('workflows.map.blocks', { count: p.blocks.length })}</small>}</button>; })}
  </div></div>;
}
