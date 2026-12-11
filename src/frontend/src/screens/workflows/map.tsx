import { useState } from 'preact/hooks';
import { Icon } from '../../lib';
import { Empty } from '../../ui';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { back, laneName, lanes, type Select } from './shared';

export function WorkflowMap({ draft, selected, select }: { draft: wf.Workflow; selected: string; select: Select }) {
  const [hovered, hover] = useState<string | null>(null);
  if (!draft.phases.length) return <Empty title={t('workflows.phase.none')} />;
  // A lane determines the column. File order determines the slot within each scope band.
  const width = 1120, column = 256, left = 80, nodeW = 210, nodeH = 40;
  const maxRows = Math.max(1, ...lanes.flatMap((lane) => [wf.PhaseScope.PROJECT, wf.PhaseScope.SPRINT].map((scope) => draft.phases.filter((p) => p.lane === lane && p.scope === scope).length)));
  const band = Math.max(230, maxRows * 100 + 100), height = band * 2 + 80;
  const points = new Map(draft.phases.map((p) => {
    const peers = draft.phases.filter((x) => x.scope === p.scope && x.lane === p.lane);
    return [p.id, { x: left + Math.max(0, lanes.indexOf(p.lane)) * column, y: 100 + (p.scope === wf.PhaseScope.PROJECT ? 0 : band) + peers.indexOf(p) * 100 }];
  }));
  return <div class="wfb-map"><div class="wfb-map-chart" role="region" aria-label={t('workflows.editor.map')}>
    <svg viewBox={`0 0 ${width} ${height}`} class="wfb-map-svg" role="img" aria-label={t('workflows.map.description')}>
      <defs><marker id="wfb-arrow" markerWidth="6" markerHeight="6" refX="5" refY="3" orient="auto"><path d="M 0 0 L 6 3 L 0 6 z" fill="currentColor" /></marker></defs>
      {lanes.map((lane, i) => <g key={lane}><text x={left + i * column} y="30" class="wfb-map-label">{laneName(lane)}</text><line x1={left + i * column - 16} y1="52" x2={left + i * column - 16} y2={height - 20} class="wfb-map-line" /></g>)}
      {[wf.PhaseScope.PROJECT, wf.PhaseScope.SPRINT].map((scope, i) => <text key={scope} x="4" y={80 + i * band} class="wfb-map-label">{scope === wf.PhaseScope.PROJECT ? t('workflows.phase.project') : t('workflows.phase.sprint')}</text>)}
      {draft.moves.map((m, i) => {
        const a = points.get(m.fromPhaseId), b = points.get(m.toPhaseId); if (!a || !b) return null;
        const backward = back(draft, m), cross = a.y < band !== b.y < band;
        const track = (backward ? Math.max(a.y, b.y) + nodeH + 28 : Math.min(a.y, b.y) - 22) + (i % 4) * (backward ? 14 : -14);
        const startX = a.x + nodeW / 2, endX = b.x + nodeW / 2;
        const startY = backward ? a.y + nodeH : a.y, endY = backward ? b.y + nodeH : b.y;
        const faded = hovered && m.fromPhaseId !== hovered && m.toPhaseId !== hovered;
        const path = cross ? `M ${a.x + nodeW} ${a.y + nodeH / 2} H ${a.x + nodeW + 12 + (i % 3) * 8} V ${b.y + nodeH / 2} H ${b.x}` : `M ${startX} ${startY} V ${track} H ${endX} V ${endY}`;
        return <g key={i} opacity={faded ? .3 : 1} class={m.by === wf.MoveActor.OWNER ? 'wfb-map-owner' : ''}><path d={path} fill="none" stroke="currentColor" stroke-dasharray={backward ? '4 4' : undefined} marker-end="url(#wfb-arrow)" /><text x={cross ? a.x + nodeW + 16 : (startX + endX) / 2} y={cross ? (a.y + b.y) / 2 : track - 3} class="wfb-map-edge-label">{m.by === wf.MoveActor.OWNER ? t('workflows.map.owner_prefix') : ''}{m.label}</text>{m.gate && <g transform={`translate(${(startX + endX) / 2 - 14},${track + 3})`}><Icon name="lock" size={12} /></g>}{m.by === wf.MoveActor.OWNER && <g transform={`translate(${(startX + endX) / 2},${track + 3})`}><Icon name="user" size={12} /></g>}</g>;
      })}
    </svg>
    {draft.phases.map((p) => { const point = points.get(p.id)!; return <button key={p.id} type="button" class="wfb-map-node" aria-current={p.id === selected ? 'true' : undefined} style={{ left: (point.x / width * 100) + '%', top: (point.y / height * 100) + '%', width: (nodeW / width * 100) + '%', minHeight: (nodeH / height * 100) + '%' }} onMouseEnter={() => hover(p.id)} onMouseLeave={() => hover(null)} onFocus={() => hover(p.id)} onBlur={() => hover(null)} onClick={() => select(p.id)}>{p.name}{p.blocks.length > 0 && <small class="muted">{t('workflows.map.blocks', { count: p.blocks.length })}</small>}</button>; })}
  </div><div class="wfb-map-legend"><span>→ {t('workflows.map.forward')}</span><span>↶ {t('workflows.map.back')}</span><span class="wfb-health wfb-warn"><Icon name="user" size={14} />{t('workflows.moves.owner')}</span><span class="wfb-health"><Icon name="lock" size={14} />{t('workflows.moves.gate')}</span></div></div>;
}
