import { Icon } from '../../lib';
import { t } from '../../texts';
import * as wf from '../../server/workflows';
import { back, gateName, sideName, type Problem, type Edit, type Select } from './shared';

export function Moves({ draft, phase, block, select, selectTransition, problems }: { problems: Problem[]; draft: wf.Workflow; phase: wf.WorkflowPhase; block?: wf.WorkflowBlock | undefined; edit: Edit; select: Select; selectTransition: (index: number) => void; readOnly: boolean }) {
  const outgoing = draft.moves.map((m, i) => ({ m, i })).filter(({ m }) => m.fromPhaseId === phase.id && (!block || m.fromBlockId === block.id));
  const incoming = draft.moves.filter((m) => m.toPhaseId === phase.id && (!block || m.toBlockId === block.id));
  return <>
    <section class="wfb-section wfb-moves-section"><h3 tabindex={-1}>{t('workflows.phase.moves')}</h3>
      {!outgoing.length && <p class={phase.lane === wf.SprintLane.DONE ? 'muted' : 'wfb-warn'}>{phase.lane === wf.SprintLane.DONE ? t('workflows.moves.ends') : t('workflows.moves.no_way')}</p>}
      <ul class="wfb-transition-list">{outgoing.map(({ m, i }) => <li key={i}><button type="button" data-move={i} class={problems.some((p) => p.move === i) ? 'wfb-warn' : ''} onClick={() => selectTransition(i)}><span aria-hidden="true">{back(draft, m) ? '↶' : '→'}</span><span><b>{m.label}</b><small>{sideName(draft, m.toPhaseId, m.toBlockId)}</small><small>{m.by === wf.MoveActor.OWNER ? t('workflows.moves.owner') : t('workflows.moves.lead')}{m.gate && ' · ' + gateName(m.gate)}</small>{problems.filter((p) => p.move === i).map((p) => <small key={p.reason} class="wfb-warn">{p.reason}</small>)}</span><Icon name="chevron-right" size={14} /></button></li>)}</ul>
    </section>
    <section class="wfb-section"><h3>{t('workflows.phase.arrives')}</h3><div class="wfb-arrivals">{incoming.length ? incoming.map((m, i) => <button class="link" type="button" key={i} onClick={() => select(m.fromPhaseId, m.fromBlockId)}>{sideName(draft, m.fromPhaseId, m.fromBlockId)} <span class="muted">({m.label})</span></button>) : <span class={!phase.first ? 'wfb-warn' : 'muted'}>{t('workflows.moves.no_arrivals')}</span>}</div></section>
  </>;
}
