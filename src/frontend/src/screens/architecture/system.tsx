// Several repositories viewed together, which a person chose on the Architecture page.
//
// The view is a proposal of the Floorplan parity work of 2026-12-18. It reads the newest saved graph of each chosen
// repository, and draws the repositories on the canvas of the Architecture board, so that a person pans, zooms and
// drills in as on the board of one repository. The overview holds one card for each repository, with an arrow wherever
// a call of one repository meets what another answers. Opening a repository shows its group: its own system view in its
// frame, with the cards of the other repositories that it calls and that call it. A card of a group opens the board of
// its own repository, where corrections and questions stay per repository. The composition is in ./system-board.ts.
//
// The server computes each link between two repositories when the page reads the view, and marks it inferred, so
// nothing of one repository is written into the graph of another. The view only reads. A repository without a saved
// graph is named as missing, and no analysis starts for it.
//
// A search in the toolbar asks the newest saved graph of each chosen repository, and of no other, with the search of one
// repository, and shows one list in which every hit names its repository. It only reads, as the rest of the view does.
//
// The combined context travels in the address. A board of a repository that the view opened carries the chosen
// repositories and the open group in the keys `combined` and `cgroup`, so a reload, a copied address and the browser's
// back and forward return to the same place, and the board offers the way back to the combined view.
//
// The view behaves the same in every deployment mode, because the server composes it from saved graphs. In Connect the
// repositories may live on different clients, and any of them may be offline.
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ArchitectureCard, ArchitectureSystem } from '@lgtm/api/architecture';
import { go, Icon } from '../../lib';
import { graphReader, readSystem } from '../../server/architecture';
import { reason, type SessionScope } from '../../server/sync';
import { t } from '../../texts';
import { Menu } from '../../ui';
import { BoardShell, BoardView, ConnectionPanel, SearchBox, type BoardLinkRef } from './board';
import { cardIcon, cardKind, cardTitle, sentence } from './board/words';
import { mergeHits, OVERVIEW, systemBoard, systemConnection, systemTitle, type CombinedHits, type RepositoryHits, type SystemBoard, type SystemEnd } from './system-board';

/** The query key of the repositories that the page shows together with its own. */
export const WITH = 'with';
/** The query key of the repository whose group the combined view shows. Absent for the overview. */
export const GROUP = 'group';
/** The query keys that a board opened from the combined view keeps: every chosen repository, the page's own first, and the open group. */
export const COMBINED = 'combined';
export const COMBINED_GROUP = 'cgroup';

/** The combined view that a board was opened from: the chosen repositories, the page's own first, and the open group. */
export interface CombinedContext { ids: string[]; group: string }

/** The combined view that the address names, or null when the board was not opened from one. */
export function combinedOf(query: URLSearchParams): CombinedContext | null {
  const ids = [...new Set((query.get(COMBINED) ?? '').split(',').filter(Boolean))].slice(0, 8);
  return ids.length >= 2 ? { ids, group: query.get(COMBINED_GROUP) ?? '' } : null;
}

/** The query keys that carry a combined view into the address of a board. */
export const combinedQuery = (context: CombinedContext): Record<string, string> =>
  ({ [COMBINED]: context.ids.join(','), ...(context.group && { [COMBINED_GROUP]: context.group }) });

/** The address of a combined view: the page of its first repository, with the others chosen and its group open. */
export function combinedAddress(context: CombinedContext): string {
  const next = new URLSearchParams({ [WITH]: context.ids.slice(1).join(','), ...(context.group && { [GROUP]: context.group }) });
  return `/r/${encodeURIComponent(context.ids[0]!)}/design/architecture?${next}`;
}

/** The other repositories that the page shows together with its own, from the address. */
export const withOf = (query: URLSearchParams, own: string): string[] =>
  [...new Set((query.get(WITH) ?? '').split(',').filter((id) => id && id !== own))].slice(0, 7);

/** The address of the page with another choice of repositories. Alone, the page has no group to show. */
export function withAddress(path: string, query: URLSearchParams, ids: readonly string[]): string {
  const next = new URLSearchParams(query);
  // A new choice starts a new combined view, so the combined view that a board came from is left behind.
  next.delete(COMBINED); next.delete(COMBINED_GROUP);
  if (ids.length) next.set(WITH, ids.join(','));
  else { next.delete(WITH); next.delete(GROUP); }
  return next.size ? `${path}?${next}` : path;
}

/** The address of the page with the group of another repository open, or with the overview when the id is empty. */
export function groupAddress(path: string, query: URLSearchParams, id: string): string {
  const next = new URLSearchParams(query);
  if (id) next.set(GROUP, id);
  else next.delete(GROUP);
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

/**
 * The address of the board of a repository. A card that holds other cards opens its inside, and any other card is
 * selected on the system view. Without a card, the board opens at its system view. With a context, the address keeps
 * the combined view that the board was opened from.
 */
export function boardAddress(repositoryId: string, card: ArchitectureCard | null, query?: Record<string, string>, context?: CombinedContext): string {
  const path = `/r/${encodeURIComponent(repositoryId)}/design/architecture`;
  const next = new URLSearchParams({
    ...(query ?? (card ? (card.children > 0 ? { at: card.id } : { item: card.id }) : {})),
    ...(context && combinedQuery(context)),
  });
  return next.size ? `${path}?${next}` : path;
}

const NO_HITS: CombinedHits = { hits: [], total: 0, picks: new Map() };

interface SystemViewProps {
  scope: SessionScope;
  /** The repository of the page, first, and the others that the person chose. */
  repositoryIds: readonly string[];
  others: readonly Choice[];
  onChange: (ids: string[]) => void;
  /** Returns to the page's own repository alone. */
  onAlone: () => void;
  /** The repository whose group is open. Empty for the overview. */
  group: string;
  onGroup: (repositoryId: string) => void;
}

export function SystemView({ scope, repositoryIds, others, onChange, onAlone, group, onGroup }: SystemViewProps) {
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

  const composed = useMemo<SystemBoard | null>(() => (system ? systemBoard(system, group) : null), [system, group]);
  const [selected, setSelected] = useState<string | null>(null);
  const [link, setLink] = useState<BoardLinkRef | null>(null);
  useEffect(() => { setSelected(null); setLink(null); }, [key, group]);

  const nameOf = (id: string) => system?.parts.find((part) => part.repositoryId === id)?.name ?? id;
  const own = nameOf(repositoryIds[0]!);
  const context: CombinedContext = { ids: [...repositoryIds], group };
  const open = (end: SystemEnd) => go(boardAddress(end.repositoryId, end.card, undefined, context));

  // ---- search across the chosen repositories, and no other ----
  const [found, setFound] = useState<CombinedHits>(NO_HITS);
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState('');
  const searchCall = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => searchCall.current?.abort(), []);
  useEffect(() => { searchCall.current?.abort(); setFound(NO_HITS); setSearching(false); setSearchError(''); }, [key]);
  const onQuery = (text: string) => {
    searchCall.current?.abort();
    setSearchError('');
    const wanted = text.trim().slice(0, 160);
    const parts = (system?.parts ?? []).filter((part) => !part.missing && part.board?.graphId);
    if (!wanted || !parts.length) { setFound(NO_HITS); setSearching(false); return; }
    const stop = searchCall.current = new AbortController();
    setSearching(true);
    void Promise.allSettled(parts.map((part) => graphReader(scope, part.board!.graphId).search(wanted, [], stop.signal))).then((answers) => {
      if (stop.signal.aborted) return;
      const results: RepositoryHits[] = [];
      const failed: string[] = [];
      answers.forEach((answer, at) => {
        const part = parts[at]!;
        if (answer.status === 'fulfilled') results.push({ repositoryId: part.repositoryId, name: part.name, ...answer.value });
        else failed.push(t('architecture.system.search_failed', { name: part.name, reason: reason(answer.reason) }));
      });
      setFound(mergeHits(results, wanted));
      setSearchError(failed.join(' '));
      setSearching(false);
    });
  };
  const pick = (id: string) => {
    const chosen = found.picks.get(id);
    if (!chosen) return;
    const { hit, repositoryId } = chosen;
    // The board that shows the card, and the card selected on it. The system view of a graph is its board without a focus.
    const root = system?.parts.find((part) => part.repositoryId === repositoryId)?.board?.focus?.id ?? hit.breadcrumbs[0]?.id ?? '';
    const at = hit.boardId === root ? '' : hit.boardId;
    go(boardAddress(repositoryId, null, { ...(at && { at }), item: hit.card!.id }, context));
  };
  const connection = composed && system && link ? systemConnection(composed, system, link.from, link.to) : null;
  // The repository whose calls the open arrow gathers. Its scan observed the place of each call.
  const caller = link ? composed?.behind.get(link.from + '\u0000' + link.to)?.[0]?.fromRepositoryId : undefined;
  const chosen = selected ? composed?.ends.get(selected) : undefined;
  const chosenCard = selected ? [...(composed?.board.cards ?? []), ...(composed?.board.usedBy ?? []), ...(composed?.board.uses ?? [])].find((card) => card.id === selected) : undefined;

  const panel = connection ? <ConnectionPanel connection={connection} loading={false}
      onOpenSource={(path) => { if (caller) go(boardAddress(caller, null, { item: 'f:' + path }, context)); }}
      onNavigate={(id) => { const end = composed?.ends.get(id) ?? endOf(composed, system, id); if (end) open(end); }}
      onPage={() => undefined} onClose={() => setLink(null)} />
    : chosen && chosenCard ? <SystemCardPanel card={chosenCard} repository={nameOf(chosen.repositoryId)} onOpen={() => open(chosen)} onClose={() => setSelected(null)} />
    : null;

  const toolbar = <>
    <SearchBox hits={found.hits} total={found.total} busy={searching} onQuery={onQuery} onPick={(hit) => { if (hit.card) pick(hit.card.id); }} />
    <ViewWithMenu others={others} chosen={repositoryIds.slice(1)} onChange={onChange} />
    <button type="button" class="btn sm arch-tool" onClick={onAlone}><Icon name="minimize-2" size={14} /><span>{t('architecture.system.alone', { name: own })}</span></button>
  </>;

  return <div class="arch-graph arch-system">
    <header class="arch-head">
      <h2>{t('architecture.system.title', { names: (system && systemTitle(system)) || repositoryIds.join(' + ') })}</h2>
    </header>
    {error && <p class="arch-strip error" role="alert">{error}{' '}
      <button type="button" class="link" onClick={() => setTurn((n) => n + 1)}>{t('action_runs.retry')}</button></p>}
    {searchError && <p class="arch-strip error" role="alert">{searchError}</p>}
    {system && system.links.length === 0 && <p class="arch-strip quiet" role="status"><Icon name="info" size={14} />{t('architecture.system.no_links')}</p>}
    <div class="arch-body"><div class="arch-board"><BoardShell panel={panel}>
      <BoardView board={composed?.board ?? null} busy={!system && !error} selected={selected} selectedLink={link} toolbar={toolbar}
        onSelect={(id) => { setSelected(id); setLink(null); }}
        onOpen={(id) => {
          const end = composed?.ends.get(id);
          if (!end) return;
          if (end.card) open(end);
          else if (end.repositoryId !== group) onGroup(end.repositoryId);
        }}
        onUp={() => onGroup('')}
        onCrumb={(id) => { if (id === OVERVIEW) onGroup(''); }}
        onLink={(from, to) => {
          // An arrow inside one repository is that repository's own, and its board shows the evidence.
          if (composed && !composed.behind.has(from + '\u0000' + to)) {
            const a = composed.ends.get(from), b = composed.ends.get(to);
            if (a?.card && b?.card && a.repositoryId === b.repositoryId) go(boardAddress(a.repositoryId, null, { from: a.card.id, to: b.card.id }, context));
            return;
          }
          setLink({ from, to }); setSelected(null);
        }}
        onPage={() => undefined} />
    </BoardShell></div></div>
  </div>;
}

/** The end of a connection that names a card of the server's view, which a group may not draw. */
function endOf(composed: SystemBoard | null, system: ArchitectureSystem | undefined, id: string): SystemEnd | undefined {
  if (!composed || !system) return undefined;
  for (const part of system.parts) {
    const prefix = part.repositoryId + ' ';
    if (!id.startsWith(prefix)) continue;
    const card = part.board?.cards.find((one) => one.id === id.slice(prefix.length));
    if (card) return { repositoryId: part.repositoryId, card };
  }
  return undefined;
}

/** The details of a card of the combined view: what it is, and the way to the board of its own repository. */
function SystemCardPanel({ card, repository, onOpen, onClose }: { card: ArchitectureCard; repository: string; onOpen: () => void; onClose: () => void }) {
  const title = cardTitle(card);
  return <aside class="archb-panel arch-system-card" aria-label={title}>
    <header class="archb-panel-head">
      <Icon name={cardIcon(card)} size={16} />
      <h2>{title}</h2>
      <button type="button" class="icon-btn" aria-label={t('architecture.system.close')} onClick={onClose}><Icon name="x" size={16} /></button>
    </header>
    <div class="archb-panel-body">
      <p class="muted">{sentence([cardKind(card), card.files > 0 && t('architecture.board.card.files', { count: card.files })])}</p>
      {card.summary && <p>{card.summary}</p>}
      <button type="button" class="btn sm" onClick={onOpen}><Icon name="arrow-up-right" size={14} />{t('architecture.system.open_board', { name: repository })}</button>
    </div>
  </aside>;
}
