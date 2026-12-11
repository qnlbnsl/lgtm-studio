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
  const unit = size('--space-1'), pitch = size('--space-6'), column = size('--space-12') * 5 + size('--space-4');
  const left = size('--space-12'), nodeW = size('--space-12') * 4;
  const line = size('--text-sm') * size('--leading-tight');
  const nodeH = Math.max(size('--space-8'), ...draft.phases.map((p) => Math.ceil(p.name.length / 24) * line + unit * 2 + (p.blocks.length ? line : 0)));
  const width = left * 2 + column * lanes.length;
  const moves = draft.moves.filter((m) => draft.phases.some((p) => p.id === m.fromPhaseId) && draft.phases.some((p) => p.id === m.toPhaseId));
  const points = new Map<string, { x: number; y: number }>();
  const tracks = new Map<wf.WorkflowMove, number>();
  const bands: { scope: wf.PhaseScope; top: number; bottom: number }[] = [];
  let cursor = pitch * 2;
  for (const scope of [wf.PhaseScope.PROJECT, wf.PhaseScope.SPRINT]) {
    const phases = draft.phases.filter((p) => p.scope === scope);
    const outgoing = moves.filter((m) => phases.some((p) => p.id === m.fromPhaseId));
    const forward = outgoing.filter((m) => !back(draft, m)), backward = outgoing.filter((m) => back(draft, m));
    const top = cursor;
    const start = top + pitch * (forward.length + 1);
    const rows = Math.max(1, ...lanes.map((lane) => phases.filter((p) => p.lane === lane).length));
    phases.forEach((p) => {
      const peers = phases.filter((other) => other.lane === p.lane);
      points.set(p.id, { x: left + Math.max(0, lanes.indexOf(p.lane)) * column, y: start + peers.indexOf(p) * (nodeH + pitch) });
    });
    const end = start + rows * (nodeH + pitch) - pitch;
    forward.forEach((m, i) => tracks.set(m, top + pitch * (i + 1)));
    backward.forEach((m, i) => tracks.set(m, end + pitch * (i + 1)));
    const bottom = end + pitch * (backward.length + 1);
    bands.push({ scope, top, bottom });
    cursor = bottom + pitch;
  }
  const height = cursor;
  // Each move owns a horizontal track. Endpoint gutters stay outside every node.
  const routes = moves.map((m) => {
    const a = points.get(m.fromPhaseId)!, b = points.get(m.toPhaseId)!;
    const outgoing = moves.filter((edge) => edge.fromPhaseId === m.fromPhaseId);
    const incoming = moves.filter((edge) => edge.toPhaseId === m.toPhaseId);
    const sourcePort = (outgoing.indexOf(m) + 1) / (outgoing.length + 1), targetPort = (incoming.indexOf(m) + 1) / (incoming.length + 1);
    const ax = a.x + nodeW, ay = a.y + nodeH * sourcePort, bx = b.x, by = b.y + nodeH * targetPort;
    const sourceX = ax + unit + sourcePort * unit * 4, targetX = bx - unit - targetPort * unit * 4;
    const track = tracks.get(m)!;
    return { m, track, middle: (sourceX + targetX) / 2, path: `M ${ax} ${ay} H ${sourceX} V ${track} H ${targetX} V ${by} H ${bx}` };
  });
  return <div class="wfb-map"><div class="wfb-map-chart" role="region" aria-label={t('workflows.editor.map')} style={{ aspectRatio: `${width} / ${height}` }}>
    <svg viewBox={`0 0 ${width} ${height}`} class="wfb-map-svg" role="img" aria-label={t('workflows.map.description')}>
      <defs><marker id="wfb-arrow" markerWidth="6" markerHeight="6" refX="5" refY="3" orient="auto"><path d="M 0 0 L 6 3 L 0 6 z" fill="context-stroke" /></marker></defs>
      {lanes.map((lane, i) => <g key={lane}><text x={left + i * column} y={pitch} class="wfb-map-label">{laneName(lane)}</text><line x1={left + i * column - unit * 6} y1={pitch * 1.5} x2={left + i * column - unit * 6} y2={height - pitch} class="wfb-map-line" /></g>)}
      {bands.map(({ scope, top }) => <text key={scope} x={unit} y={top} class="wfb-map-label">{scope === wf.PhaseScope.PROJECT ? t('workflows.phase.project') : t('workflows.phase.sprint')}</text>)}
      {routes.map(({ m, path, track, middle }, i) => {
        const faded = hovered && m.fromPhaseId !== hovered && m.toPhaseId !== hovered;
        const marks = Number(!!m.gate) + Number(m.by === wf.MoveActor.OWNER);
        const markWidth = marks * unit * 4;
        return <g key={i} opacity={faded ? .3 : 1} class={m.by === wf.MoveActor.OWNER ? 'wfb-map-owner' : ''}>
          <path d={path} fill="none" stroke="currentColor" stroke-dasharray={back(draft, m) ? '4 4' : undefined} marker-end="url(#wfb-arrow)" />
          <text x={Math.max(left + markWidth, Math.min(width - left - markWidth, middle))} y={track - unit * 2} text-anchor="middle" class="wfb-map-edge-label">{m.label}</text>
          {marks > 0 && <g transform={`translate(${middle - markWidth / 2},${track - unit * 1.5})`}>
            <rect width={markWidth} height={unit * 3} fill="var(--color-bg)" />
            {m.gate && <Icon name="lock" size={unit * 3} />}
            {m.by === wf.MoveActor.OWNER && <g transform={`translate(${m.gate ? unit * 4 : 0},0)`}><Icon name="user" size={unit * 3} /></g>}
          </g>}
        </g>;
      })}
    </svg>
    {draft.phases.map((p) => { const point = points.get(p.id)!; return <button key={p.id} type="button" class="wfb-map-node" aria-current={p.id === selected ? 'true' : undefined} style={{ left: (point.x / width * 100) + '%', top: (point.y / height * 100) + '%', width: (nodeW / width * 100) + '%', height: (nodeH / height * 100) + '%' }} onMouseEnter={() => hover(p.id)} onMouseLeave={() => hover(null)} onFocus={() => hover(p.id)} onBlur={() => hover(null)} onClick={() => select(p.id)}>{p.name}{p.blocks.length > 0 && <small class="muted">{t('workflows.map.blocks', { count: p.blocks.length })}</small>}</button>; })}
  </div><div class="wfb-map-legend"><span>→ {t('workflows.map.forward')}</span><span>↶ {t('workflows.map.back')}</span><span class="wfb-health wfb-warn"><Icon name="user" size={14} />{t('workflows.moves.owner')}</span><span class="wfb-health"><Icon name="lock" size={14} />{t('workflows.moves.gate')}</span></div></div>;
}
