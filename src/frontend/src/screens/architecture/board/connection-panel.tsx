// The evidence of one arrow of the map: every single connection that it gathers, and the source that shows each one.
import { ArchitectureBasis as Basis, type ArchitectureCard, type ArchitectureConnection } from '@lgtm/api/architecture';
import { Icon } from '../../../lib';
import { t } from '../../../texts';
import { EvidenceList, Term } from './parts';
import type { ConnectionPanelProps } from './types';
import { cardIcon, cardTitle, linkKindExplanation, linkKindName, sentence } from './words';
import '../../../css/architecture-board.css';

/** How a connection is known, as one sentence. An observed connection and an inferred one never read alike. */
function basisSentence(c: ArchitectureConnection): string {
  if (c.basis === Basis.OBSERVED) return t('architecture.board.connection.observed');
  const who = c.statedBy === 'person' ? t('architecture.board.connection.by_person') : c.statedBy === 'agent' ? t('architecture.board.connection.by_agent') : t('architecture.board.connection.inferred');
  return c.reason ? t('architecture.board.connection.reason', { who, reason: c.reason }) : who;
}

export function ConnectionPanel({ connection, loading, page = 0, pageSize = 50, saving = false, onOpenSource, onNavigate, onHide, onAsk, onPage, onClose }: ConnectionPanelProps) {
  const from = connection?.from ?? null, to = connection?.to ?? null;
  const end = (card: ArchitectureCard) => <button type="button" class="archb-end" onClick={() => onNavigate(card.id)}><Icon name={cardIcon(card)} size={14} /><span>{cardTitle(card)}</span></button>;
  if (!connection || !from || !to) return <aside class="archb-panel" aria-label={t('architecture.board.connection.region')} aria-busy={loading ? 'true' : undefined}>
    <header class="archb-panel-head">
      <h2>{t('architecture.board.connection.region')}</h2>
      <button type="button" class="icon-btn" aria-label={t('architecture.board.connection.close')} onClick={() => onClose()}><Icon name="x" size={16} /></button>
    </header>
    <div class="archb-panel-body">
      {loading ? <p class="archb-panel-state" role="status"><Icon name="loader-circle" size={14} class="spin" />{t('architecture.board.connection.loading')}</p>
        : <p class="archb-panel-state">{t('architecture.board.connection.none')}</p>}
    </div>
  </aside>;

  const list = connection.connections, total = Math.max(connection.total, list.length);
  const pages = Math.max(1, Math.ceil(total / pageSize)), first = page * pageSize + 1;
  const observed = list.filter((c) => c.basis === Basis.OBSERVED).length, inferred = list.length - observed;
  const crosses = list.some((c) => c.crossesProcess);
  const title = t('architecture.board.link.title', { from: cardTitle(from), to: cardTitle(to) });

  return <aside class="archb-panel archb-connection" aria-label={t('architecture.board.connection.region_of', { title })} aria-busy={loading ? 'true' : undefined}>
    <header class="archb-panel-head">
      <Icon name="link" size={16} />
      <h2>{t('architecture.board.connection.region')}</h2>
      <button type="button" class="icon-btn" aria-label={t('architecture.board.connection.close')} onClick={() => onClose()}><Icon name="x" size={16} /></button>
    </header>
    <div class="archb-panel-body">
      <div class="archb-panel-lead">
        <p class="archb-ends">{end(from)}<Icon name="arrow-right" size={14} /><span class="archb-sr">{t('architecture.board.connection.uses')}</span>{end(to)}</p>
        {onAsk && <button type="button" class="btn sm" onClick={() => onAsk([from.id, to.id])}><Icon name="message-square" size={14} />{t('architecture.board.menu.ask_link')}</button>}
        <p class="archb-summary">{sentence([
          t('architecture.board.link.connections', { count: total }),
          list.length > 0 && observed > 0 && t('architecture.board.connection.count_observed', { count: observed }),
          list.length > 0 && inferred > 0 && t('architecture.board.connection.count_inferred', { count: inferred }),
        ])}</p>
        {crosses && <p class="archb-hint archb-crossing"><Icon name="arrow-right-from-line" size={12} />{t('architecture.board.connection.crosses')}</p>}
      </div>
      {list.length === 0 ? <p class="archb-none">{t('architecture.board.connection.empty')}</p> : <ol class="archb-connections" start={first}>
        {list.map((c, i) => <li key={i} class="archb-one" data-basis={c.basis === Basis.OBSERVED ? 'observed' : 'inferred'}>
          <p class="archb-ends">{c.from ? end(c.from) : null}<Icon name="arrow-right" size={12} /><span class="archb-sr">{t('architecture.board.connection.uses')}</span>{c.to ? end(c.to) : null}</p>
          <p class="archb-one-kind">
            <Term class="badge outline" word={linkKindName(c.kind)} explanation={linkKindExplanation(c.kind)} />
            {c.label && <span class="mono">{c.label}</span>}
            {c.crossesProcess && <span class="badge info"><Icon name="arrow-right-from-line" size={11} />{t('architecture.board.connection.other_process')}</span>}
          </p>
          <p class="archb-basis"><Icon name={c.basis === Basis.OBSERVED ? 'eye' : 'circle-help'} size={12} />{basisSentence(c)}</p>
          {c.evidence.length > 0 && <EvidenceList evidence={c.evidence} onOpenSource={onOpenSource} label={t('architecture.board.connection.evidence', { number: first + i })} />}
        </li>)}
      </ol>}
      {pages > 1 && <div class="archb-panel-pager" role="group" aria-label={t('architecture.board.connection.pages')}>
        <button type="button" class="btn sm" disabled={page <= 0 || loading} onClick={() => onPage(page - 1)}><Icon name="chevron-left" size={14} />{t('architecture.board.connection.previous')}</button>
        <span class="num">{t('architecture.board.connection.range', { first, last: first + list.length - 1, total })}</span>
        <button type="button" class="btn sm" disabled={page >= pages - 1 || loading} onClick={() => onPage(page + 1)}>{t('architecture.board.connection.next')}<Icon name="chevron-right" size={14} /></button>
      </div>}
      {onHide && <div class="archb-section archb-hide">
        <button type="button" class="btn sm" disabled={saving} onClick={() => onHide(from.id, to.id)}><Icon name="eye-off" size={14} />{t('architecture.board.connection.hide')}</button>
        <p class="archb-hint">{t('architecture.board.connection.hide_hint')}</p>
      </div>}
    </div>
  </aside>;
}
