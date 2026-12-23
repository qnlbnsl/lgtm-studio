// Several repositories viewed together, which a person chose on the Architecture page.
//
// The view is a proposal of the Floorplan parity work of 2026-12-18. It reads the newest saved graph of each chosen
// repository, and draws the repositories on the canvas of the Architecture board, so that a person pans, zooms and
// drills in as on the board of one repository. Since the parity work of 2026-12-19, the overview holds one card for each
// deployable part of each repository, such as a website, an interface for programs or a worker, named with its
// repository, with an arrow wherever a call of one part meets what another answers. Beside the parts stand the shared
// libraries, the stores and the external services of each repository, and a host that several repositories call is one
// card. A repository without deployable parts, or without a saved graph, is one card, and opening it shows its group:
// its own system view in its frame, with the cards of the other repositories that it calls and that call it. A part,
// or a card of a group, opens the board of its own repository, where corrections and questions stay per repository.
// The composition is in ./system-board.ts.
//
// The parity work of 2026-12-19 composes the flows and the tour across repositories at view time from the saved flows
// of the chosen repositories (./system-flows.ts). A flow crosses only at a call that the server linked. No question to
// an agent spans repositories: the questions stay on the board of each repository.
//
// The server computes each link between two repositories when the page reads the view, and marks it inferred, so
// nothing of one repository is written into the graph of another. The view only reads. A repository without a saved
// graph is named as missing, and no analysis starts for it.
//
// A search in the toolbar asks the newest saved graph of each chosen repository, and of no other, with the search of one
// repository, and shows one list in which every hit names its repository. It only reads, as the rest of the view does.
//
// The combined context travels in the address: the chosen repositories (`with`), the open group (`group`), the selected
// card (`sel`), the place of the canvas once the person moved it (`view`), and the step of the tour (`xflow`, `xstep`).
// A board of a repository that the view opened carries the same context in the keys of CARRIED, so a reload, a copied
// address and the browser's back and forward return to the same place, and the board offers the way back.
//
// The view behaves the same in every deployment mode, because the server composes it from saved graphs. In Connect the
// repositories may live on different runners, and any of them may be offline.
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ArchitectureCard, ArchitectureSystem } from '@lgtm/api/architecture';
import { go, Icon, parseRoute, swap } from '../../lib';
import { graphReader, readSystem } from '../../server/architecture';
import { reason, type SessionScope } from '../../server/sync';
import { t } from '../../texts';
import { Menu } from '../../ui';
import { BoardShell, BoardView, ConnectionPanel, SearchBox, type BoardLinkRef, type BoardMark, type BoardPoint } from './board';
import { cardIcon, cardKind, cardTitle, sentence } from './board/words';
import { mergeHits, OVERVIEW, partCard, repositoryCard, systemBoard, systemConnection, systemTitle, type CombinedHits, type RepositoryHits, type SystemBoard, type SystemEnd } from './system-board';
import { crossingFlows, flowGroups, flowRepositories, tourPlace, tourStep, type CombinedFlow, type CombinedStep, type RepositoryFlows } from './system-flows';

/** The query key of the repositories that the page shows together with its own. */
export const WITH = 'with';
/** The query key of the repository whose group the combined view shows. Absent for the overview. */
export const GROUP = 'group';
/** The query keys of the selected card, of the place of the canvas, and of the step of the tour of the combined view. */
export const SEL = 'sel', VIEW = 'view', XFLOW = 'xflow', XSTEP = 'xstep';
/** The query keys that a board opened from the combined view keeps: every chosen repository, the page's own first, and the open group. */
export const COMBINED = 'combined';
export const COMBINED_GROUP = 'cgroup';
/** The keys of a combined view, and the keys that keep each of them in the address of a board. */
const CARRIED = [[GROUP, COMBINED_GROUP], [SEL, 'csel'], [VIEW, 'cview'], [XFLOW, 'cxflow'], [XSTEP, 'cxstep']] as const;
type ViewKey = typeof CARRIED[number][0];

/** The combined view that a board was opened from: the chosen repositories, the page's own first, and its place. */
export interface CombinedContext {
  ids: string[];
  group: string;
  /** The selected card, the place of the canvas, and the step of the tour. Each is absent when the view had none. */
  sel?: string; view?: string; xflow?: string; xstep?: string;
}

/** The combined view that the address names, or null when the board was not opened from one. */
export function combinedOf(query: URLSearchParams): CombinedContext | null {
  const ids = [...new Set((query.get(COMBINED) ?? '').split(',').filter(Boolean))].slice(0, 8);
  if (ids.length < 2) return null;
  const context: CombinedContext = { ids, group: '' };
  for (const [key, kept] of CARRIED) { const value = query.get(kept); if (value) context[key as ViewKey] = value; }
  return context;
}

/** The query keys that carry a combined view into the address of a board. */
export function combinedQuery(context: CombinedContext): Record<string, string> {
  const out: Record<string, string> = { [COMBINED]: context.ids.join(',') };
  for (const [key, kept] of CARRIED) { const value = context[key as ViewKey]; if (value) out[kept] = value; }
  return out;
}

/** The address of a combined view: the page of its first repository, with the others chosen and its place. */
export function combinedAddress(context: CombinedContext): string {
  const next = new URLSearchParams({ [WITH]: context.ids.slice(1).join(',') });
  for (const [key] of CARRIED) { const value = context[key as ViewKey]; if (value) next.set(key, value); }
  return `/r/${encodeURIComponent(context.ids[0]!)}/design/architecture?${next}`;
}

/** The combined view that an address of the page names. */
export function contextOf(query: URLSearchParams, ids: readonly string[]): CombinedContext {
  const context: CombinedContext = { ids: [...ids], group: '' };
  for (const [key] of CARRIED) { const value = query.get(key); if (value) context[key as ViewKey] = value; }
  return context;
}

/** The place of the canvas that an address keeps, as `cx,cy,zoom`. */
export function pointOfText(text: string | null | undefined): BoardPoint | null {
  if (!text) return null;
  const [cx, cy, k] = text.split(',').map(Number);
  return Number.isFinite(cx) && Number.isFinite(cy) && Number.isFinite(k) && k! > 0 ? { cx: cx!, cy: cy!, k: k! } : null;
}
export const textOfPoint = (point: BoardPoint | null): string => (point ? `${point.cx},${point.cy},${point.k}` : '');

/** The other repositories that the page shows together with its own, from the address. */
export const withOf = (query: URLSearchParams, own: string): string[] =>
  [...new Set((query.get(WITH) ?? '').split(',').filter((id) => id && id !== own))].slice(0, 7);

/** The address of the page with another choice of repositories. Alone, the page has no group to show. */
export function withAddress(path: string, query: URLSearchParams, ids: readonly string[]): string {
  const next = new URLSearchParams(query);
  // A new choice starts a new combined view, so the combined view that a board came from is left behind.
  for (const key of [COMBINED, ...CARRIED.map(([, kept]) => kept)]) next.delete(key);
  // The selection and the place of the canvas belong to the old choice. A step of the tour stays while its flow keeps
  // both of its repositories, and goes at once when the person removed one of them.
  next.delete(SEL); next.delete(VIEW);
  const page = /^\/r\/([^/?]+)/.exec(path)?.[1];
  const kept = new Set([...ids, ...(page ? [decodeURIComponent(page)] : [])]);
  const flow = next.get(XFLOW);
  if (!ids.length || (flow && !flowRepositories(flow).every((id) => kept.has(id)))) { next.delete(XFLOW); next.delete(XSTEP); }
  if (ids.length) next.set(WITH, ids.join(','));
  else { next.delete(WITH); next.delete(GROUP); }
  return next.size ? `${path}?${next}` : path;
}

/** The address of the page with the group of another repository open, or with the overview when the id is empty. */
export function groupAddress(path: string, query: URLSearchParams, id: string): string {
  const next = new URLSearchParams(query);
  if (id) next.set(GROUP, id);
  else next.delete(GROUP);
  // Another board: its own selection and place.
  next.delete(SEL); next.delete(VIEW);
  return next.size ? `${path}?${next}` : path;
}

export interface Choice { id: string; name: string }

/** The menu that chooses other repositories to view together with this one. */
export function ViewWithMenu({ others, chosen, onChange }: { others: readonly Choice[]; chosen: readonly string[]; onChange: (ids: string[]) => void }) {
  return <Menu class="btn arch-tool" label={t('architecture.system.menu')} tip={t('architecture.system.menu')} side="right" disabled={!others.length}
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
  /** The query of the page's address, which holds the place of the view. */
  query: URLSearchParams;
}

/** Changes keys of the page's address. A new entry of the history, or the same entry for a place that only follows. */
function moveTo(change: Record<string, string | null>, replace: boolean): void {
  const now = parseRoute();
  const next = new URLSearchParams(now.query);
  for (const [key, value] of Object.entries(change)) { if (value) next.set(key, value); else next.delete(key); }
  const address = next.size ? `${now.path}?${next}` : now.path;
  if (replace) swap(address); else go(address);
}

export function SystemView({ scope, repositoryIds, others, onChange, onAlone, query }: SystemViewProps) {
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

  const group = query.get(GROUP) ?? '';
  const selected = query.get(SEL) || null;
  const kept = query.get(VIEW);
  const onGroup = (id: string) => { const now = parseRoute(); go(groupAddress(now.path, now.query, id)); };
  const composed = useMemo<SystemBoard | null>(() => (system ? systemBoard(system, group) : null), [system, group]);
  const [link, setLink] = useState<BoardLinkRef | null>(null);
  useEffect(() => { setLink(null); }, [key, group]);

  const nameOf = (id: string) => system?.parts.find((part) => part.repositoryId === id)?.name ?? id;
  const own = nameOf(repositoryIds[0]!);
  const context = contextOf(query, repositoryIds);
  const open = (end: SystemEnd) => go(boardAddress(end.repositoryId, end.card, undefined, context));

  // ---- the saved flows of the chosen repositories, and the flows that cross between them ----
  const [saved, setSaved] = useState<RepositoryFlows[]>([]);
  useEffect(() => {
    let alive = true;
    const parts = (system?.parts ?? []).filter((part) => !part.missing && part.board?.graphId);
    // A repository whose flows cannot be read adds none. Its cards and links still show.
    void Promise.allSettled(parts.map((part) => graphReader(scope, part.board!.graphId).graph(part.repositoryId))).then((answers) => {
      if (!alive) return;
      setSaved(answers.flatMap((answer, at) => (answer.status === 'fulfilled'
        ? [{ repositoryId: parts[at]!.repositoryId, name: parts[at]!.name, flows: answer.value.flows }] : [])));
    });
    return () => { alive = false; };
  }, [scope, system]);
  const crossing = useMemo<CombinedFlow[]>(() => (system ? crossingFlows(system, saved) : []), [system, saved]);
  const groups = flowGroups(saved, crossing, t('architecture.system.flows_across'));
  const at = tourPlace(crossing, query.get(XFLOW) ?? '', Math.max(0, Number(query.get(XSTEP) ?? '1') - 1));
  const playing = at ? crossing[at.flow]! : null;
  const current = at && playing ? playing.steps[at.step]! : null;
  const play = (flow: number, step: number) => moveTo({ [XFLOW]: crossing[flow]!.id, [XSTEP]: String(step + 1) }, false);
  // The card of the open board that holds the step: the deployable part of its process, or its whole repository.
  const stepCard = current && composed ? cardOfStep(composed, current) : null;
  const marks = useMemo(() => new Map<string, BoardMark>(stepCard ? [[stepCard, { tone: 'current', note: current!.step.label }]] : []), [stepCard, current]);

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
  const select = (id: string | null) => moveTo({ [SEL]: id }, true);

  const panel = connection ? <ConnectionPanel connection={connection} loading={false}
      onOpenSource={(path) => { if (caller) go(boardAddress(caller, null, { item: 'f:' + path }, context)); }}
      onNavigate={(id) => { const end = composed?.ends.get(id) ?? endOf(composed, system, id); if (end) open(end); }}
      onPage={() => undefined} onClose={() => setLink(null)} />
    : chosen && chosenCard ? <SystemCardPanel card={chosenCard} repository={nameOf(chosen.repositoryId)} onOpen={() => open(chosen)}
      onGroup={chosen.card && group !== chosen.repositoryId ? () => onGroup(chosen.repositoryId) : undefined} onClose={() => select(null)} />
    : null;

  const toolbar = <>
    <SearchBox compact hits={found.hits} total={found.total} busy={searching} onQuery={onQuery} onPick={(hit) => { if (hit.card) pick(hit.card.id); }} />
    <Menu class="btn arch-tool" label={t('architecture.system.flows')} tip={t('architecture.system.flows')} side="right" disabled={!groups.length}
      trigger={<><Icon name="route" size={14} /><span>{t('architecture.system.flows')}</span></>}
      items={groups.flatMap((one) => [
        { heading: one.name },
        ...one.flows.map((flow) => ({
          id: (one.repositoryId || 'across') + ':' + flow.id, icon: one.repositoryId ? 'route' : 'git-merge', label: flow.title,
          onSelect: () => (one.repositoryId
            ? go(boardAddress(one.repositoryId, null, { flow: flow.id }, context))
            : play(crossing.findIndex((each) => each.id === flow.id), 0)),
        })),
      ])} />
    <button type="button" class="btn sm arch-tool" data-combined-tour data-tip={t('architecture.system.tour')} aria-pressed={!!playing} disabled={!crossing.length} onClick={() => play(0, 0)}>
      <Icon name="milestone" size={14} /><span>{t('architecture.system.tour')}</span>
    </button>
    <ViewWithMenu others={others} chosen={repositoryIds.slice(1)} onChange={onChange} />
    <button type="button" class="btn sm arch-tool" data-tip={t('architecture.system.alone', { name: own })} onClick={onAlone}><Icon name="minimize-2" size={14} /><span>{t('architecture.system.alone', { name: own })}</span></button>
  </>;

  return <div class="arch-graph arch-system">
    {error && <p class="arch-strip error" role="alert">{error}{' '}
      <button type="button" class="link" onClick={() => setTurn((n) => n + 1)}>{t('action_runs.retry')}</button></p>}
    {searchError && <p class="arch-strip error" role="alert">{searchError}</p>}
    {system && system.links.length === 0 && <p class="arch-strip quiet" role="status"><Icon name="info" size={14} />{t('architecture.system.no_links')}</p>}
    <div class="arch-body"><div class="arch-board"><BoardShell panel={panel}>
      <BoardView board={composed?.board ?? null} busy={!system && !error} selected={selected} selectedLink={link} toolbar={toolbar} marks={marks}
        head={<h2 class="archb-sr">{t('architecture.system.title', { names: (system && systemTitle(system)) || repositoryIds.join(' + ') })}</h2>}
        dock={<>
          {playing && current && at && <TourStrip flow={playing} step={current} at={at.step} total={playing.steps.length}
            onPrevious={() => { const to = tourStep(crossing, at, -1); if (to) play(to.flow, to.step); }}
            onNext={() => { const to = tourStep(crossing, at, 1); if (to) play(to.flow, to.step); }}
            first={!tourStep(crossing, at, -1)} last={!tourStep(crossing, at, 1)}
            onOpen={() => go(boardAddress(current.repositoryId, null, { flow: current.flowId, step: String(current.index + 1) }, context))}
            onClose={() => moveTo({ [XFLOW]: null, [XSTEP]: null }, false)} />}
        </>}
        view={pointOfText(kept)} onView={(point) => moveTo({ [VIEW]: textOfPoint(point) || null }, true)}
        onSelect={(id) => { select(id); setLink(null); }}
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
          setLink({ from, to }); select(null);
        }}
        onPage={() => undefined} />
    </BoardShell></div></div>
  </div>;
}

/** The card of a combined board that holds a step: its own card, the one card of its repository that runs the step's process, or the card of the whole repository. */
function cardOfStep(composed: SystemBoard, step: CombinedStep): string | null {
  // A store or an external service of the step that the overview draws as a card of its own.
  const own = partCard(step.repositoryId, step.step.itemId);
  if (composed.ends.has(own)) return own;
  const service = composed.services.get(own);
  if (service && composed.ends.has(service)) return service;
  const mine = [...composed.ends].filter(([, end]) => end.repositoryId === step.repositoryId);
  const byProcess = mine.filter(([, end]) => end.card && step.step.process && end.card.process === step.step.process);
  if (byProcess.length === 1) return byProcess[0]![0];
  const whole = repositoryCard(step.repositoryId);
  return composed.ends.has(whole) ? whole : null;
}

/** The strip of the tour across repositories: the step, the repository that holds it, and the way to its own board. */
function TourStrip({ flow, step, at, total, first, last, onPrevious, onNext, onOpen, onClose }: {
  flow: CombinedFlow; step: CombinedStep; at: number; total: number; first: boolean; last: boolean;
  onPrevious: () => void; onNext: () => void; onOpen: () => void; onClose: () => void;
}) {
  return <section class="arch-strip arch-system-tour" aria-label={t('architecture.flow.player', { title: flow.title })}>
    <p class="arch-system-tour-head">
      <b>{flow.title}</b>
      <span class="muted">{t('architecture.flow.counter', { step: at + 1, total })}</span>
    </p>
    <p class="arch-system-tour-step">
      <span data-step-repository>{step.name}</span>
      {step.crossing && <span class="badge" data-step-crossing>{t('architecture.system.crosses_into', { name: step.name })}</span>}
      <b data-step-label>{step.step.label || step.step.itemId}</b>
      {step.step.note && <span>{step.step.note}</span>}
    </p>
    <div class="arch-system-tour-actions">
      <button type="button" class="btn sm" disabled={first} onClick={onPrevious}><Icon name="chevron-left" size={14} />{t('architecture.guide.previous')}</button>
      <button type="button" class="btn sm" disabled={last} onClick={onNext}>{t('architecture.guide.next')}<Icon name="chevron-right" size={14} /></button>
      <button type="button" class="btn sm" data-step-open onClick={onOpen}><Icon name="arrow-up-right" size={14} />{t('architecture.system.open_step', { name: step.name })}</button>
      <button type="button" class="icon-btn" aria-label={t('architecture.system.tour_close')} onClick={onClose}><Icon name="x" size={16} /></button>
    </div>
  </section>;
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
function SystemCardPanel({ card, repository, onOpen, onGroup, onClose }: {
  card: ArchitectureCard; repository: string; onOpen: () => void; onGroup?: (() => void) | undefined; onClose: () => void;
}) {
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
      {onGroup && <button type="button" class="btn sm" onClick={onGroup}><Icon name="layers" size={14} />{t('architecture.system.open_group', { name: repository })}</button>}
    </div>
  </aside>;
}
