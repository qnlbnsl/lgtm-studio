// Several repositories viewed together, which a person chose on the Architecture page.
//
// The view is a proposal of the Floorplan parity work of 2026-12-18. It reads the newest saved graph of each chosen
// repository and shows each one's system view as its own group. A request of one repository that meets an endpoint of
// another is listed above the groups as a link, and the two cards that it joins are marked. The server computes that
// link when the page reads the view, and marks it inferred, so nothing of one repository is written into the graph of
// another.
//
// The view only reads. A repository without a saved graph is named as missing, and no analysis starts for it. Its
// cards open the board of their own repository, where corrections and questions stay per repository.
//
// The view behaves the same in every deployment mode, because the server composes it from saved graphs. In Connect the
// repositories may live on different clients, and any of them may be offline.
import { useEffect, useState } from 'preact/hooks';
import type { ArchitectureCard, ArchitectureSystem, ArchitectureSystemLink } from '@lgtm/api/architecture';
import { go, Icon } from '../../lib';
import { readSystem } from '../../server/architecture';
import { reason, type SessionScope } from '../../server/sync';
import { t } from '../../texts';
import { Menu } from '../../ui';
import { basisName, cardIcon, cardKind, cardTitle } from './board/words';

/** The query key of the repositories that the page shows together with its own. */
export const WITH = 'with';

/** The other repositories that the page shows together with its own, from the address. */
export const withOf = (query: URLSearchParams, own: string): string[] =>
  [...new Set((query.get(WITH) ?? '').split(',').filter((id) => id && id !== own))].slice(0, 7);

/** The address of the page with another choice of repositories. */
export function withAddress(path: string, query: URLSearchParams, ids: readonly string[]): string {
  const next = new URLSearchParams(query);
  if (ids.length) next.set(WITH, ids.join(','));
  else next.delete(WITH);
  return next.size ? `${path}?${next}` : path;
}

export interface Choice { id: string; name: string }

/** The menu that chooses other repositories to view together with this one. */
export function ViewWithMenu({ others, chosen, onChange }: { others: readonly Choice[]; chosen: readonly string[]; onChange: (ids: string[]) => void }) {
  return <Menu class="btn arch-tool" label={t('architecture.system.menu')} disabled={!others.length}
    trigger={<><Icon name="layers" size={14} /><span>{t('architecture.system.menu')}</span></>}
    items={others.map((other) => ({
      id: other.id, icon: 'folder-git-2', label: other.name, checked: chosen.includes(other.id),
      onSelect: () => onChange(chosen.includes(other.id) ? chosen.filter((id) => id !== other.id) : [...chosen, other.id]),
    }))} />;
}

const boardAddress = (repositoryId: string, itemId: string): string =>
  `/r/${encodeURIComponent(repositoryId)}/design/architecture?${new URLSearchParams({ at: itemId })}`;

interface SystemViewProps {
  scope: SessionScope;
  /** The repository of the page, first, and the others that the person chose. */
  repositoryIds: readonly string[];
  others: readonly Choice[];
  onChange: (ids: string[]) => void;
  /** Returns to the page's own repository alone. */
  onAlone: () => void;
}

export function SystemView({ scope, repositoryIds, others, onChange, onAlone }: SystemViewProps) {
  const [system, setSystem] = useState<ArchitectureSystem>();
  const [error, setError] = useState('');
  const [turn, setTurn] = useState(0);
  const key = repositoryIds.join(',');
  useEffect(() => {
    const stop = new AbortController();
    setError('');
    readSystem(scope, repositoryIds, stop.signal).then((next) => { if (!stop.signal.aborted) setSystem(next); },
      (e) => { if (!stop.signal.aborted) setError(reason(e)); });
    return () => stop.abort();
  }, [scope, key, turn]);

  const parts = system?.parts ?? [];
  const nameOf = (id: string) => parts.find((part) => part.repositoryId === id)?.name ?? id;
  const cardOf = (repositoryId: string, id: string): ArchitectureCard | undefined =>
    parts.find((part) => part.repositoryId === repositoryId)?.board?.cards.find((card) => card.id === id);
  const label = (repositoryId: string, id: string) => { const card = cardOf(repositoryId, id); return card ? cardTitle(card) : id; };
  const links = system?.links ?? [];
  const linked = (repositoryId: string, id: string): ArchitectureSystemLink[] =>
    links.filter((link) => (link.fromRepositoryId === repositoryId && link.from === id) || (link.toRepositoryId === repositoryId && link.to === id));
  const own = nameOf(repositoryIds[0]!);

  return <div class="arch-graph arch-system">
    <header class="arch-head">
      <h2>{t('architecture.system.title', { names: parts.map((part) => part.name).join(' + ') || repositoryIds.join(' + ') })}</h2>
    </header>
    <div class="arch-system-tools">
      <ViewWithMenu others={others} chosen={repositoryIds.slice(1)} onChange={onChange} />
      <button type="button" class="btn arch-tool" onClick={onAlone}><Icon name="minimize-2" size={14} /><span>{t('architecture.system.alone', { name: own })}</span></button>
    </div>
    {error && <p class="arch-strip error" role="alert">{error}{' '}
      <button type="button" class="link" onClick={() => setTurn((n) => n + 1)}>{t('action_runs.retry')}</button></p>}
    {!system && !error && <p class="arch-wait muted" role="status">{t('architecture.watch.loading')}</p>}
    {system && <>
      <section class="arch-system-links" aria-label={t('architecture.system.links')}>
        <h3>{t('architecture.system.links')}</h3>
        {links.length === 0 ? <p class="muted">{t('architecture.system.no_links')}</p>
          : <ul>{links.map((link) => <li key={[link.fromRepositoryId, link.from, link.toRepositoryId, link.to].join('|')} class="arch-system-link">
            <span>{nameOf(link.fromRepositoryId)} · {label(link.fromRepositoryId, link.from)}</span>
            <Icon name="arrow-right" size={14} />
            <span>{nameOf(link.toRepositoryId)} · {label(link.toRepositoryId, link.to)}</span>
            <code>{link.label}</code>
            <span class="arch-system-link-basis">{basisName(link.basis)}</span>
            <span class="muted">{t('architecture.system.requests', { count: link.connections })}</span>
          </li>)}</ul>}
      </section>
      <div class="arch-system-parts">
        {parts.map((part) => <section key={part.repositoryId} class="arch-system-part" aria-label={part.name} data-missing={part.missing || undefined}>
          <h3>{part.name}</h3>
          {part.missing ? <p class="muted">{t('architecture.system.missing')}</p>
            : <ul class="arch-system-cards">
              {(part.board?.cards ?? []).map((card) => {
                const joins = linked(part.repositoryId, card.id);
                return <li key={card.id}>
                  <button type="button" class="arch-system-card" data-linked={joins.length ? '' : undefined}
                    onClick={() => go(boardAddress(part.repositoryId, card.id))}>
                    <span class="arch-system-card-head"><Icon name={cardIcon(card)} size={14} /><strong>{cardTitle(card)}</strong></span>
                    <span class="muted">{cardKind(card)}</span>
                    {card.summary && <span class="arch-system-card-summary">{card.summary}</span>}
                    {joins.length > 0 && <span class="arch-system-card-joins"><Icon name="link" size={12} />
                      {joins.map((link) => (link.fromRepositoryId === part.repositoryId ? nameOf(link.toRepositoryId) : nameOf(link.fromRepositoryId))).join(', ')}</span>}
                  </button>
                </li>;
              })}
            </ul>}
        </section>)}
      </div>
    </>}
  </div>;
}
