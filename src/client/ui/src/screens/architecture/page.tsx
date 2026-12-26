// The Architecture page of a repository.
//
// The owner decided on 2026-12-15 that Architecture opens on demand. Opening this page follows the saved state of the
// repository and calls nothing else until that state arrives. An analysis starts only from the Start, Retry and
// Refresh buttons. The server owns the job, so a reload returns to the same job and never starts another.
//
// The page has five views, chosen by `phaseOf`: it waits for the state, it offers a first analysis, it shows a first
// analysis at work, it shows one that ended badly, or it shows a saved graph. A saved graph stays readable while a
// job refreshes it and while its runner is offline.
//
// The person's place is in the address (see ./place). The drawing components are in ./board and take props only.
//
// A blueprint is a map that the agent planned from a specification before the code exists. It is kept apart from the
// scanned map. When both exist, the scanned map is the default view and `plan=1` in the address shows the blueprint.
// A repository with only a blueprint shows the blueprint, and offers a first analysis beside it. A design review of the
// shown version starts from the strip of the blueprint, and a current review marks the planned cards it names.
//
// The page behaves the same in every deployment mode. The runner that holds the chosen checkout scans it, and the
// server keeps the job and the graph. With one runner the person has one checkout to choose, and with several
// runners the start panel names the runner of each checkout.
import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { createPortal } from 'preact';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  ArchitectureCorrectionKind, ArchitectureItemKind,
  type ArchitectureBoard, type ArchitectureCard, type ArchitectureFlow, type ArchitectureGraph, type ArchitectureGraphInfo, type ArchitectureHit, type ArchitectureItem,
  type ArchitectureBlueprint, type ArchitectureState, type GetArchitectureConnectionResponse,
} from '@lgtm/api/architecture';
import { cx, FRAMED, go, Icon, parseRoute, persist, remember, store, swap, update, useKey, useMedia, useRoute } from '../../lib';
import {
  ArchitectureExportFormat, askArchitecture, cancelAnalysis, exportArchitecture, graphReader, jobRunning, removeCorrection, saveCorrection,
  setMapForAgents, sourcePath, startAnalysis, startBlueprint, startReview, undoBlueprint, watchArchitecture, type BoardQuery, type ExportContents, type ExportedFile,
} from '../../server/architecture';
import { captureSession, reason, type SessionScope } from '../../server/sync';
import { t } from '../../texts';
import type { Project, State } from '../../types';
import { Menu, NotConnected } from '../../ui';
import { useAccount, type AccountChoice } from './account';
import { ChatPanel, type About } from './ask';
import { BoardShell, BoardView, ConnectionPanel, FilterMenu, ItemPanel, SearchBox, type BoardMark, type CorrectionDraft } from './board';
import { setTechnicalWords } from './board/words';
import { availableParts, ExportPageDialog, type ExportKind } from './export-page';
import { AnswerStrip, FindingStrip, FlowStrip, NoteStrip, TourStrip, WholeAnswer, type Editing } from './guide';
import { copyText } from '../../secure-context';
import { LIST_ICONS, ListPanel, listCount, listTitle } from './lists';
import { answerPointers, boardOf, findingPointers, fixRequest, cardsOn, chainOf, fallbacks, flowPointers, marksFor, pathAncestors, pathIn, phaseOf, plain, recentBoardIds, screenFlow, screensOf, sharedBoard, stepIn, type Pointer } from './logic';
import { BlueprintPanel, ReviewPanel, buildRequest, findingsFor, reviewByCard, type StartBlueprint } from './blueprint';
import { goBack, guided, HOME, lead, LISTS, moveTo, placeAddress, readPlace, settle, TRACED, WHOLE_ANSWER, type PanelName, type Place } from './place';
import { EndedPanel, GraphHead, JobStrip, RunningPanel, StartPanel, type StartAnalysis } from './start';
import { sideSlot, sideSlotHeld } from '../../side-slot';
import { combinedAddress, combinedOf, SystemView, ViewWithMenu, withAddress, withOf, type Choice } from './system';
import '../../css/architecture.css';

const missing = (error: unknown): boolean => ConnectError.from(error).code === Code.NotFound;

/**
 * Changes the place in the address. The change reads the address as it is now, so two changes in a row both count.
 * A move to another board that the person asked for adds an entry to the history, so the Back of the browser returns
 * to the board before. Every other change replaces the entry, so that a correction of the page never needs two Backs.
 */
function setPlace(change: (place: Place) => Place, visit = false): void {
  const now = parseRoute();
  const was = readPlace(now.query);
  const next = change(was);
  const address = placeAddress(now.path, now.query, next);
  if (visit && (next.focus !== was.focus || next.graph !== was.graph)) go(address);
  else swap(address);
}

/** The key of the address that shows the blueprint instead of the scanned map. */
const PLAN = 'plan';

/** Shows the blueprint or the scanned map. The place on the board belongs to one of them, so it starts again. */
function showPlan(on: boolean): void {
  const now = parseRoute();
  const query = new URLSearchParams(now.query);
  if (on) query.set(PLAN, '1'); else query.delete(PLAN);
  go(placeAddress(now.path, query, HOME));
}

/**
 * What the page learned about the items of one repository: the boards above each item, and its name.
 * It outlives a graph, so an item that a refresh removed can fall back to the board that held it.
 */
interface Memory { trails: Map<string, string[]>; names: Map<string, string> }
const memories = new Map<string, Memory>();
function memoryOf(repositoryId: string): Memory {
  let memory = memories.get(repositoryId);
  if (!memory) memories.set(repositoryId, memory = { trails: new Map(), names: new Map() });
  return memory;
}

/** The widest window that is laid out as a phone. The shell of the board turns its panel into a sheet at the same width. */
const PHONE = '(max-width: 860px)';
/** The width of the page below which a list and the board together leave too little room to follow a flow. */
const TIGHT = 900;
/** The most items of one focused board, as the server draws it. */
const FOCUSED_CARDS = 48;

/** True when an element is narrower than a width. */
function useNarrow(element: { current: HTMLElement | null }, width: number): boolean {
  const [narrow, setNarrow] = useState(false);
  useEffect(() => {
    const el = element.current;
    if (!el || typeof ResizeObserver === 'undefined') return undefined;
    const read = () => setNarrow(el.clientWidth > 0 && el.clientWidth < width);
    read();
    const observer = new ResizeObserver(read);
    observer.observe(el);
    return () => observer.disconnect();
  }, [width]);
  return narrow;
}

/** Hands an exported file to the browser as a download, under the name that the server gave. */
function download(file: ExportedFile, fallback: string): void {
  const url = URL.createObjectURL(new Blob(file.parts as BlobPart[], { type: file.mediaType || 'application/octet-stream' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = file.fileName || fallback;
  document.body.append(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/** The key under which the browser remembers the switch for technical detail. */
const TECHNICAL = 'architecture.technical';
/** The repositories whose tour this browser has shown, newest last. */
const TOURED = 'architecture.toured';
const toured = (): string[] => { const seen = persist<unknown>(TOURED, []); return Array.isArray(seen) ? seen.filter((id): id is string => typeof id === 'string') : []; };
const markToured = (repositoryId: string) => remember(TOURED, [...toured().filter((id) => id !== repositoryId), repositoryId].slice(-100));

export function ArchitecturePage({ s, project }: { s: State; project: Project }) {
  const repositoryId = project.repo;
  const [scope] = useState(captureSession);
  const [state, setState] = useState<ArchitectureState>();
  const [watchError, setWatchError] = useState('');
  const [starting, setStarting] = useState(false);
  const [cancelling, setCancelling] = useState(false);
  const [jobError, setJobError] = useState('');
  const [jobNotice, setJobNotice] = useState('');
  const [planError, setPlanError] = useState('');
  const [planning, setPlanning] = useState(false);
  const route = useRoute();
  const alive = useRef(true);
  useEffect(() => () => { alive.current = false; }, []);

  // Opening the page only follows the saved state. This is the one call that the page makes by itself.
  useEffect(() => {
    if (!scope) return undefined;
    return watchArchitecture(scope, repositoryId, (next) => { setState(next); setWatchError(''); }, setWatchError);
  }, [scope, repositoryId]);

  useKey((e) => {
    if (e.key === 'Escape' && !e.defaultPrevented && store.state.ui.focus && !store.state.dialog) update((st) => { st.ui.focus = false; });
  }, []);

  const running = jobRunning(state?.job);
  const start: StartAnalysis = (choice) => {
    // One job runs for a repository. A second Start is refused here, and the server refuses it as well.
    if (!scope || starting || running) return;
    setStarting(true); setJobError(''); setJobNotice('');
    startAnalysis(scope, repositoryId, choice).then((reply) => {
      if (!alive.current) return;
      const { job } = reply;
      if (job) setState((held) => held && { ...held, job });
      if (reply.alreadyRunning) setJobNotice(t('architecture.job.already_running'));
    }, (e) => { if (alive.current) setJobError(reason(e)); }).finally(() => { if (alive.current) setStarting(false); });
  };
  // A blueprint starts only from the button of its form. It runs as the one job of the repository.
  const plan: StartBlueprint = (choice) => {
    if (!scope || starting || running) return;
    setStarting(true); setPlanError(''); setJobNotice('');
    startBlueprint(scope, repositoryId, choice).then((reply) => {
      if (!alive.current) return;
      const { job } = reply;
      if (reply.alreadyRunning) setJobNotice(t('architecture.job.already_running'));
      // The watch can bring the same job further along before this answer arrives. Then the watch is newer.
      else if (job) setState((held) => held && (held.job?.id === job.id ? held : { ...held, job }));
      setPlanning(false);
    }, (e) => { if (alive.current) setPlanError(reason(e)); }).finally(() => { if (alive.current) setStarting(false); });
  };
  // A design review starts only from the button of its form, for the version that the page shows. It is refused while
  // another job runs.
  const review: StartBlueprint = (choice) => {
    const version = state?.blueprint?.version;
    if (!scope || starting || running || !version) return;
    setStarting(true); setPlanError(''); setJobNotice('');
    startReview(scope, repositoryId, version, choice).then((reply) => {
      if (!alive.current) return;
      const { job } = reply;
      if (job) setState((held) => held && (held.job?.id === job.id ? held : { ...held, job }));
    }, (e) => { if (alive.current) setPlanError(reason(e)); }).finally(() => { if (alive.current) setStarting(false); });
  };
  const cancel = () => {
    const job = state?.job;
    if (!scope || !job || cancelling) return;
    setCancelling(true); setJobError('');
    cancelAnalysis(scope, job.id).then((ended) => {
      if (alive.current && ended) setState((held) => held && { ...held, job: ended });
    }, (e) => { if (alive.current) setJobError(reason(e)); }).finally(() => { if (alive.current) setCancelling(false); });
  };

  const phase = phaseOf(state);
  const focus = !!s.ui.focus;
  const busy = starting || running;
  // The other repositories that the person chose to view together with this one. Nothing combines them by default.
  const together = withOf(route.query, repositoryId);
  const others: Choice[] = s.repos.filter((repo) => repo.id !== repositoryId).map((repo) => ({ id: repo.id, name: repo.name }));
  const viewWith = (ids: string[]) => { const now = parseRoute(); go(withAddress(now.path, now.query, ids)); };
  const blueprint = state?.blueprint?.graph ? state.blueprint : undefined;
  // The scanned map is the default view. A blueprint shows when the address asks for it, or when there is no scanned map.
  const planned = !!blueprint && (route.query.get(PLAN) === '1' || !state?.graph);
  const offer = <BlueprintOffer s={s} scope={scope} repositoryId={repositoryId} open={planning} busy={busy} error={planError} onOpen={setPlanning} onStart={plan} />;
  return <section class={cx('arch', focus && 'focus')} aria-label={t('architecture.title')} data-phase={phase}>
    {focus && phase !== 'graph' && <button type="button" class="btn sm arch-unfocus" onClick={() => update((st) => { st.ui.focus = false; })}>
      <Icon name="minimize-2" size={13} />{t('architecture.toolbar.leave_focus')}
    </button>}
    {watchError && state && <p class="arch-strip quiet" role="status"><Icon name="wifi-off" size={14} />{t('architecture.watch.lost', { reason: watchError })}</p>}
    {!scope ? <NotConnected what={t('architecture.title')} />
      : !state ? (watchError
        ? <p class="arch-wait error-text" role="alert">{t('architecture.watch.failed', { reason: watchError })}</p>
        : <p class="arch-wait muted" role="status">{t('architecture.watch.loading')}</p>)
      : planned ? <GraphView key="plan" s={s} scope={scope} repositoryId={repositoryId} state={state} newest={blueprint!.graph!} focus={focus} others={others} onViewWith={viewWith}
          starting={starting} cancelling={cancelling} jobError={jobError} jobNotice={jobNotice} onStart={start} onCancel={cancel}
          blueprint={blueprint} planError={planError} onPlan={plan} onReview={review} />
      : phase === 'start' ? <>{offer}<StartPanel s={s} scope={scope} repositoryId={repositoryId} busy={busy} error={jobError} onStart={start} /></>
      : phase === 'running' ? <RunningPanel job={state.job!} cancelling={cancelling} onCancel={cancel} notice={jobNotice} />
      : phase === 'ended' ? <>{offer}<EndedPanel s={s} scope={scope} repositoryId={repositoryId} busy={busy} error={jobError} onStart={start} job={state.job!} /></>
      : together.length ? <SystemView scope={scope} repositoryIds={[repositoryId, ...together]} others={others} onChange={viewWith} onAlone={() => viewWith([])}
          query={route.query} />
      : <GraphView key="map" s={s} scope={scope} repositoryId={repositoryId} state={state} newest={state.graph!} focus={focus} others={others} onViewWith={viewWith}
          starting={starting} cancelling={cancelling} jobError={jobError} jobNotice={jobNotice} onStart={start} onCancel={cancel}
          hasBlueprint={!!blueprint} planError={planError} onPlan={plan} />}
  </section>;
}

/** The way to a first blueprint beside the start of an analysis: one button that opens the form. */
function BlueprintOffer({ s, scope, repositoryId, open, busy, error, onOpen, onStart }: {
  s: State; scope: SessionScope | null; repositoryId: string; open: boolean; busy: boolean; error: string; onOpen: (open: boolean) => void; onStart: StartBlueprint;
}) {
  if (open) return <BlueprintPanel s={s} scope={scope} repositoryId={repositoryId} mode="new" busy={busy} error={error} onStart={onStart} onClose={() => onOpen(false)} />;
  return <div class="arch-actions arch-plan-offer">
    <button type="button" class="btn" disabled={busy} onClick={() => onOpen(true)}><Icon name="pencil-ruler" size={13} />{t('architecture.blueprint.plan')}</button>
  </div>;
}

interface GraphViewProps {
  s: State;
  scope: SessionScope;
  repositoryId: string;
  state: ArchitectureState;
  newest: ArchitectureGraphInfo;
  focus: boolean;
  starting: boolean;
  cancelling: boolean;
  jobError: string;
  jobNotice: string;
  onStart: StartAnalysis;
  onCancel: () => void;
  /** The other repositories that the person can view together with this one. */
  others: readonly Choice[];
  onViewWith: (ids: string[]) => void;
  /** The blueprint that the view shows instead of a scanned map. */
  blueprint?: ArchitectureBlueprint | undefined;
  /** True when the repository holds a blueprint beside the scanned map that the view shows. */
  hasBlueprint?: boolean;
  /** Why the last blueprint call failed. */
  planError: string;
  onPlan: StartBlueprint;
  /** Starts a design review of the blueprint that the view shows. */
  onReview?: StartBlueprint;
}

/** Where the items of one graph sit: the boards above each item, and the items that the graph does not hold. */
interface Located { graphId: string; chains: Map<string, string[]>; lost: Set<string> }
const NO_HITS: { hits: ArchitectureHit[]; total: number; text: string } = { hits: [], total: 0, text: '' };

function GraphView(props: GraphViewProps) {
  const { s, scope, repositoryId, newest, focus, starting, cancelling, jobError, jobNotice, onStart, onCancel, others, onViewWith, blueprint, hasBlueprint, planError, onPlan, onReview } = props;
  // A blueprint has no earlier graphs and no answers: those belong to the scanned map.
  const planned = !!blueprint;
  const state: ArchitectureState = planned ? { ...props.state, history: [], answers: [] } : props.state;
  const hasMap = !!props.state.graph;
  const route = useRoute();
  const address = route.query.toString();
  const place = useMemo(() => readPlace(route.query), [address]);
  const memory = memoryOf(repositoryId);
  /** The items of the focused board that the page shows, if any. */
  const focusedCards = useRef<Set<string>>(new Set());
  const root = useRef<HTMLDivElement>(null);
  // A phone lays the page out in sheets. A page beside another pane can be tight in a wide window.
  const narrow = useMedia(PHONE);
  const tight = useNarrow(root, TIGHT) || narrow;
  // On a wide window the Architecture conversation opens in the column beside the views, where the repository agent
  // talks, and the map keeps its width. The page asks the shell for the column, and draws into it once it is there.
  const columnWide = !useMedia('(max-width: 1100px)');
  const sideId = 'architecture:' + repositoryId;
  const inColumn = place.chat && !planned && columnWide;
  const claimed = useRef(false);
  useEffect(() => {
    if (!inColumn) return undefined;
    claimed.current = true;
    update((st) => { st.ui.sideView = { id: sideId, label: t('architecture.ask.chat_title') }; });
    return () => {
      claimed.current = false;
      update((st) => { if (st.ui.sideView?.id === sideId) st.ui.sideView = null; });
    };
  }, [inColumn, sideId]);
  // The conversation button of the views takes the column back for the repository agent, and that closes this conversation.
  const holdsColumn = s.ui.sideView?.id === sideId;
  useEffect(() => {
    if (inColumn && claimed.current && store.state.ui.sideView?.id !== sideId) setPlace((p) => ({ ...p, chat: false }));
  }, [holdsColumn]);
  // Asking about an item opens the conversation, and its field takes the focus once it is drawn, which can be in the column.
  const focusAsk = useRef(false);
  useEffect(() => {
    if (!focusAsk.current) return;
    const field = document.getElementById('arch-ask-field');
    if (field) { focusAsk.current = false; field.focus(); }
  });
  const alive = useRef(true);
  useEffect(() => () => { alive.current = false; }, []);

  // ---- the graph that the board shows: the newest, or an earlier one from the history ----
  const earlier = place.graph && place.graph !== newest.id ? state.history.find((g) => g.id === place.graph) : undefined;
  const info = earlier ?? newest;
  const graphId = info.id;
  const rootId = info.rootId;
  const [notice, setNotice] = useState('');
  useEffect(() => {
    if (!place.graph || earlier) return;
    if (place.graph !== newest.id) setNotice(t('architecture.notice.graph_gone'));
    setPlace((p) => ({ ...p, graph: '' }));
  }, [place.graph, !!earlier, newest.id]);

  // A correction or a batch of descriptions changes a graph that keeps its identifier. The page counts its own
  // changes, hears of the others from the watch, and reads again.
  const [revision, setRevision] = useState(0);
  const reader = useMemo(() => graphReader(scope, graphId, state.correctionsVersion), [scope, graphId, revision, state.correctionsVersion]);

  // ---- the lists of the graph, read once for each graph ----
  const [held, setHeld] = useState<ArchitectureGraph>();
  const [graphError, setGraphError] = useState('');
  const [graphTurn, setGraphTurn] = useState(0);
  useEffect(() => {
    let current = true;
    setGraphError('');
    reader.graph(repositoryId).then((g) => { if (current) setHeld(g); }, (e) => { if (current) setGraphError(reason(e)); });
    return () => { current = false; };
  }, [reader, graphTurn]);
  const graph = held?.info?.id === graphId ? held : undefined;

  // ---- where items sit, learned from boards and items of this graph ----
  const locatedRef = useRef<Located>({ graphId, chains: new Map(), lost: new Set() });
  const [, redraw] = useState(0);
  // Another graph can place the same item elsewhere, so what one graph taught is not carried to the next.
  if (locatedRef.current.graphId !== graphId) locatedRef.current = { graphId, chains: new Map(), lost: new Set() };
  const located = locatedRef.current;
  const relocate = useCallback((change: (now: Located) => Located | undefined) => {
    const now = locatedRef.current;
    // An answer for a graph that the person has left changes nothing.
    if (now.graphId !== graphId) return;
    const next = change(now);
    if (next && alive.current) { locatedRef.current = next; redraw((n) => n + 1); }
  }, [graphId]);
  const learn = useCallback((entries: [string, string[], string][]) => {
    relocate((now) => {
      let chains: Map<string, string[]> | undefined;
      for (const [id, chain, name] of entries) {
        if (!id) continue;
        memory.trails.set(id, chain);
        if (name) memory.names.set(id, name);
        if (now.chains.get(id)?.join('\n') !== chain.join('\n')) (chains ??= new Map(now.chains)).set(id, chain);
      }
      return chains && { ...now, chains };
    });
  }, [memory, relocate]);
  const learnBoard = useCallback((board: ArchitectureBoard) => {
    // A focused board draws its cards from any depth under the system view, so it teaches only their names.
    if (focusedCards.current.size && board.cards.length && board.cards.every((card) => focusedCards.current.has(card.id))) {
      for (const card of board.cards) if (card.label) memory.names.set(card.id, card.label);
      return;
    }
    const focusId = plain(board.focus?.id ?? '', rootId);
    const above = chainOf(focusId, board.breadcrumbs, rootId);
    const inside = focusId ? [...above, focusId] : [''];
    learn([[focusId, above, board.focus?.label ?? ''], ...board.cards.map((card): [string, string[], string] => [card.id, inside, card.label])]);
    for (const card of [...board.usedBy, ...board.uses]) if (card.label) memory.names.set(card.id, card.label);
  }, [learn, rootId, memory]);
  const learnItem = useCallback((item: ArchitectureItem) => {
    const id = plain(item.card?.id ?? '', rootId);
    learn([[id, chainOf(id, item.breadcrumbs, rootId), item.card?.label ?? '']]);
  }, [learn, rootId]);
  /** The boards above an item. It asks the server for the item when no board showed it yet, and only once. */
  const asked = useRef<{ reader: unknown; calls: Map<string, Promise<string[] | undefined>> }>({ reader, calls: new Map() });
  if (asked.current.reader !== reader) asked.current = { reader, calls: new Map() };
  const locate = useCallback((id: string): Promise<string[] | undefined> => {
    const known = locatedRef.current.graphId === graphId ? locatedRef.current.chains.get(id) : undefined;
    if (known) return Promise.resolve(known);
    if (!id) return Promise.resolve([]);
    const { calls } = asked.current;
    let call = calls.get(id);
    if (!call) {
      call = reader.item(id).then((item) => {
        learnItem(item);
        return chainOf(id, item.breadcrumbs, rootId);
      }, (e) => {
        if (missing(e)) relocate((now) => now.lost.has(id) ? undefined : { ...now, lost: new Set([...now.lost, id]) });
        else calls.delete(id);
        return undefined;
      });
      calls.set(id, call);
    }
    return call;
  }, [reader, learnItem, relocate, rootId, graphId]);

  // ---- the board of the place ----
  const hidden = place.hiddenKinds.join('.') + '/' + place.hiddenStatuses.join('.');
  // A focused board holds only the items of the playing flow or answer, in order, as Floorplan's boards of an answer and
  // of a screen do. A screen's board holds its walkthrough first and then everything behind it: the components that it
  // draws, every request that it makes, the code that answers and the data, also off the walkthrough's path. A tour and a
  // traced path move across the usual boards.
  // The walkthrough of each screen, made once for each graph. A static screen plays itself alone.
  const screenFlows = useMemo(() => new Map((graph?.screens ?? []).map((screen) => {
    const flow = screenFlow(screen);
    return [flow.id, { screen, flow }] as const;
  })), [graph]);
  const oneIds = useMemo(() => {
    // The Recent work board holds the changed files together, grouped by the task that explains them.
    if (place.recent && place.tour < 0 && !place.flow && !place.answer) return recentBoardIds(graph, FOCUSED_CARDS);
    if (!place.one || place.tour >= 0) return [];
    const screen = place.flow ? screenFlows.get(place.flow)?.screen : undefined;
    const playing = place.flow ? graph?.flows.find((f) => f.id === place.flow) ?? screenFlows.get(place.flow)?.flow : undefined;
    const answered = !place.flow && place.answer ? state.answers.find((a) => a.id === place.answer) : undefined;
    const ids = playing ? [...playing.steps.map((one) => one.itemId), ...(screen?.behind ?? [])] : answered ? answered.items.map((one) => one.itemId) : [];
    return [...new Set(ids.map((id) => plain(id, rootId)).filter(Boolean))].slice(0, FOCUSED_CARDS);
  }, [place.one, place.recent, place.tour, place.flow, place.answer, graph, screenFlows, state.answers, rootId]);
  focusedCards.current = new Set(oneIds);
  const query: BoardQuery = useMemo(() => oneIds.length
    ? { itemId: '', page: 0, itemIds: oneIds, hiddenKinds: place.hiddenKinds, hiddenStatuses: place.hiddenStatuses }
    : { itemId: place.focus, page: place.page, hiddenKinds: place.hiddenKinds, hiddenStatuses: place.hiddenStatuses },
  [place.focus, place.page, hidden, oneIds.join('\n')]);
  const [board, setBoard] = useState<ArchitectureBoard | null>(null);
  const [boardBusy, setBoardBusy] = useState(true);
  const [boardError, setBoardError] = useState('');
  const [boardTurn, setBoardTurn] = useState(0);
  /** The first of some items whose board the graph can show. An item that the graph does not hold is passed over. */
  const firstBoard = async (ids: readonly string[], signal: AbortSignal): Promise<{ id: string; label: string } | undefined> => {
    for (const id of ids) {
      if (signal.aborted) return undefined;
      try {
        const next = await reader.board({ ...query, itemId: id, page: 0 }, signal);
        return { id, label: next.focus?.label ?? '' };
      } catch (e) {
        if (!missing(e)) throw e;
      }
    }
    return undefined;
  };
  /**
   * The board that shows the files beside a lost item, found by a search for the folders above it, nearest first.
   * A graph draws a folder as a card only in a large area, so the folder of a file is often no item of the graph.
   */
  const boardNear = async (id: string, signal: AbortSignal): Promise<{ id: string; label: string } | undefined> => {
    const folders = pathAncestors(id).filter((one) => one.startsWith('d:')).map((one) => one.slice(2)).slice(0, 3);
    for (const folder of folders) {
      if (signal.aborted) return undefined;
      const { hits } = await reader.search(folder.slice(0, 160), [ArchitectureItemKind.FILE, ArchitectureItemKind.FOLDER], signal);
      // A file or a folder that lies directly in the folder is a card of the board that stands for the folder.
      const hit = hits.find((one) => one.card && one.card.id !== id && one.card.path.startsWith(folder + '/') && !one.card.path.slice(folder.length + 1).includes('/'));
      if (!hit) continue;
      const boardId = plain(hit.boardId, rootId);
      const shown = await firstBoard([boardId], signal);
      if (shown) return shown;
    }
    return undefined;
  };
  useEffect(() => {
    const stop = new AbortController();
    const show = (next: ArchitectureBoard) => { setBoard(next); setBoardBusy(false); setBoardError(''); learnBoard(next); };
    const ready = reader.boardNow(query);
    if (ready) { show(ready); return undefined; }
    setBoardBusy(true); setBoardError('');
    void (async () => {
      try {
        const next = await reader.board(query, stop.signal);
        if (!stop.signal.aborted) show(next);
      } catch (e) {
        if (stop.signal.aborted) return;
        if (!missing(e) || !query.itemId) { setBoardBusy(false); setBoardError(reason(e)); return; }
        // The item of the address is not in this graph any more. The nearest board above it takes its place.
        // The page knows the boards above an item that it has shown before. After a reload it knows nothing, and
        // then the path inside the identifier names the file and the folders above the item.
        const lost = query.itemId;
        const gone = memory.names.get(lost) ?? (pathIn(lost) || lost);
        const known = fallbacks(memory.trails.get(lost));
        const above = [...new Set([...known.slice(0, -1), ...pathAncestors(lost)])];
        try {
          let shown = await firstBoard(above, stop.signal);
          // No folder above the item is a card of this graph. A search for the folders finds the board that shows their files.
          if (shown === undefined && !stop.signal.aborted) shown = await boardNear(lost, stop.signal);
          if (shown === undefined && !stop.signal.aborted) shown = await firstBoard([''], stop.signal);
          if (stop.signal.aborted) return;
          if (shown === undefined) { setBoardBusy(false); setBoardError(reason(e)); return; }
          const { id, label } = shown;
          setNotice(t('architecture.notice.item_gone', { item: gone, shown: id ? label || id : t('architecture.words.system_view') }));
          setPlace((p) => moveTo(p, id));
        } catch (inner) {
          if (!stop.signal.aborted) { setBoardBusy(false); setBoardError(reason(inner)); }
        }
      }
    })();
    return () => stop.abort();
  }, [reader, query, boardTurn]);

  // ---- the details of the selected item ----
  const [item, setItem] = useState<ArchitectureItem | null>(null);
  const [itemBusy, setItemBusy] = useState(false);
  useEffect(() => {
    if (!place.item) { setItem(null); setItemBusy(false); return undefined; }
    const stop = new AbortController();
    setItemBusy(true);
    reader.item(place.item, stop.signal).then((next) => {
      if (stop.signal.aborted) return;
      setItem(next); setItemBusy(false); learnItem(next);
    }, (e) => {
      if (stop.signal.aborted) return;
      setItemBusy(false);
      setNotice(missing(e) ? t('architecture.notice.selection_gone', { item: memory.names.get(place.item) ?? place.item }) : reason(e));
      setPlace((p) => ({ ...p, item: '' }));
    });
    return () => stop.abort();
  }, [reader, place.item]);

  // ---- the connections behind the open link ----
  const [connection, setConnection] = useState<GetArchitectureConnectionResponse | null>(null);
  const [connectionBusy, setConnectionBusy] = useState(false);
  const [connectionPage, setConnectionPage] = useState(0);
  useEffect(() => { setConnectionPage(0); }, [place.from, place.to]);
  useEffect(() => {
    if (!place.from || !place.to) { setConnection(null); return undefined; }
    const stop = new AbortController();
    setConnectionBusy(true);
    reader.connection(place.from, place.to, connectionPage, stop.signal).then((next) => {
      if (!stop.signal.aborted) { setConnection(next); setConnectionBusy(false); }
    }, (e) => {
      if (stop.signal.aborted) return;
      setConnectionBusy(false);
      setNotice(missing(e) ? t('architecture.notice.link_gone') : reason(e));
      setPlace((p) => ({ ...p, from: '', to: '' }));
    });
    return () => stop.abort();
  }, [reader, place.from, place.to, connectionPage]);

  // ---- search ----
  const [found, setFound] = useState(NO_HITS);
  const [searching, setSearching] = useState(false);
  const searchCall = useRef<AbortController | undefined>(undefined);
  const searchItems = useCallback(async (text: string, signal: AbortSignal) => (await reader.search(text.slice(0, 160), [], signal)).hits, [reader]);
  const onQuery = (text: string) => {
    searchCall.current?.abort();
    const wanted = text.trim();
    if (!wanted) { setFound(NO_HITS); setSearching(false); return; }
    const stop = searchCall.current = new AbortController();
    setSearching(true);
    reader.search(wanted.slice(0, 160), [], stop.signal).then((result) => {
      if (!stop.signal.aborted) { setFound({ ...result, text: wanted }); setSearching(false); }
    }, (e) => {
      if (stop.signal.aborted) return;
      setFound(NO_HITS); setSearching(false); setNotice(reason(e));
    });
  };
  useEffect(() => () => searchCall.current?.abort(), []);
  // The item panel searches for the other end of a path, a move or a link. Its results stay apart from the search box.
  const [targets, setTargets] = useState<ArchitectureCard[]>([]);
  const targetCall = useRef<AbortController | undefined>(undefined);
  const onTargetQuery = (text: string) => {
    targetCall.current?.abort();
    if (!text.trim()) { setTargets([]); return; }
    const stop = targetCall.current = new AbortController();
    searchItems(text.trim(), stop.signal).then((hits) => { if (!stop.signal.aborted) setTargets(hits.flatMap((hit) => hit.card ? [hit.card] : [])); }, () => {});
  };
  useEffect(() => () => targetCall.current?.abort(), []);

  // ---- moving the board ----
  /** The page of a board that draws a card. A board with many cards has several pages. */
  const pageOf = useCallback(async (boardId: string, cardId: string): Promise<number> => {
    if (!cardId) return 0;
    const base = { itemId: boardId, hiddenKinds: place.hiddenKinds, hiddenStatuses: place.hiddenStatuses };
    try {
      for (let page = 0, pages = 1; page < Math.min(pages, 12); page++) {
        const next = await reader.board({ ...base, page });
        if (cardsOn(next).has(cardId)) return page;
        pages = next.pages;
      }
    } catch { /* The board effect reports a board that cannot be read. */ }
    return 0;
  }, [reader, hidden]);
  /** Moves the board to the board that shows an item, and selects the item when asked. */
  const showItem = useCallback(async (id: string, select: boolean) => {
    const target = plain(id, rootId);
    const chain = await locate(target);
    if (!alive.current) return;
    if (!chain) { setNotice(t('architecture.notice.selection_gone', { item: memory.names.get(target) ?? target })); return; }
    const boardId = boardOf(chain);
    const page = await pageOf(boardId, target);
    if (alive.current) setPlace((p) => ({ ...moveTo(p, boardId, select ? target : ''), page, chat: select ? false : p.chat }), true);
  }, [locate, pageOf, rootId, memory]);

  // ---- what leads the board: the tour, a flow or an answer ----
  const [traced, setTraced] = useState<{ key: string; flow?: ArchitectureFlow | undefined; busy: boolean; error: string }>({ key: '', busy: false, error: '' });
  const traceKey = place.flow === TRACED && place.traceFrom && place.traceTo ? JSON.stringify([graphId, place.traceFrom, place.traceTo]) : '';
  useEffect(() => {
    if (!traceKey) return undefined;
    const stop = new AbortController();
    setTraced({ key: traceKey, busy: true, error: '' });
    reader.trace(place.traceFrom, place.traceTo, stop.signal).then(
      (flow) => { if (!stop.signal.aborted) setTraced({ key: traceKey, flow, busy: false, error: '' }); },
      (e) => { if (!stop.signal.aborted) setTraced({ key: traceKey, busy: false, error: reason(e) }); },
    );
    return () => stop.abort();
  }, [reader, traceKey]);
  const tour = graph?.tour ?? [];
  // The tour starts on its own the first time this browser opens the map of a repository at its start, as Floorplan's
  // tour runs on the first visit. A place in the address, such as a board, an item or a list, wins.
  const plainStart = !guided(place) && !place.focus && !place.item && !place.list && !place.from;
  useEffect(() => {
    // The tour of a blueprint never counts as the tour of the repository's map.
    if (!graph || !tour.length || FRAMED || planned) return;
    if (toured().includes(repositoryId)) return;
    markToured(repositoryId);
    if (plainStart) setPlace((p) => (guided(p) ? p : lead(p, { tour: 0 })));
  }, [graph, repositoryId]);
  // A flow is one of the graph, a traced path, or the walkthrough of a screen.
  const flow = place.flow === TRACED ? (traced.key === traceKey ? traced.flow : undefined)
    : graph?.flows.find((f) => f.id === place.flow) ?? (place.flow ? screenFlows.get(place.flow)?.flow : undefined);
  const answers = state.answers.filter((a) => a.graphId === graphId);
  const answer = place.answer ? answers.find((a) => a.id === place.answer) : undefined;
  const finding = place.finding ? graph?.findings.find((f) => f.id === place.finding && !f.dismissed) : undefined;
  const kind = place.tour >= 0 && tour.length ? 'tour' : flow ? 'flow' : answer ? 'answer' : finding ? 'finding' : '';
  const ordered = kind === 'tour' || kind === 'flow' || !!answer?.walkthrough;
  const pointers: Pointer[] = useMemo(() => kind === 'tour' ? tour.map((stop) => ({ itemId: stop.itemId, note: stop.note, joined: false }))
    : kind === 'flow' ? flowPointers(flow!) : kind === 'answer' ? answerPointers(answer!) : kind === 'finding' ? findingPointers(finding!) : [], [kind, tour, flow, answer, finding]);
  const current = stepIn(kind === 'tour' ? place.tour : place.step, pointers.length);
  const pointerIds = pointers.map((p) => plain(p.itemId, rootId)).join('\n');
  // Every step needs its place in the graph, so that the board can mark it. Each item is asked for once.
  useEffect(() => {
    for (const id of new Set(pointerIds.split('\n'))) if (id && !located.chains.has(id) && !located.lost.has(id)) void locate(id);
  }, [pointerIds, locate, located]);

  const driven = useRef('');
  const driveKey = !kind ? '' : [graphId, kind, place.flow || place.answer || place.finding, traceKey, ordered ? current : 'all', oneIds.length ? 'one' : ''].join('|');
  useEffect(() => {
    if (!driveKey) { driven.current = ''; return; }
    if (driven.current === driveKey) return;
    // A focused board holds every step, so a step changes only the marks.
    if (oneIds.length) { driven.current = driveKey; return; }
    const idOf = (pointer: Pointer) => plain(pointer.itemId, rootId);
    const settled = (id: string) => !id || located.chains.has(id) || located.lost.has(id);
    if (ordered) {
      const pointer = pointers[current];
      if (!pointer || !settled(idOf(pointer))) return;
      driven.current = driveKey;
      const id = idOf(pointer);
      const chain = id ? located.chains.get(id) : [];
      if (!chain) return;
      const boardId = boardOf(chain);
      void pageOf(boardId, id).then((page) => { if (alive.current) setPlace((p) => p.focus === boardId && p.page === page ? p : { ...moveTo(p, boardId), page }); });
    } else {
      // An answer that is a set shows the smallest board that holds all of its items.
      if (!pointers.every((pointer) => settled(idOf(pointer)))) return;
      driven.current = driveKey;
      const chains = pointers.map(idOf).filter((id) => located.chains.has(id)).map((id) => [...located.chains.get(id)!]);
      if (!chains.length) return;
      const boardId = sharedBoard(chains);
      setPlace((p) => p.focus === boardId ? p : moveTo(p, boardId));
    }
  }, [driveKey, located, pointers, current, ordered]);

  // An answer that arrives while the page is open is drawn at once. The answers of earlier visits wait to be chosen.
  const seen = useRef<Set<string> | null>(null);
  const answerIds = state.answers.map((a) => a.id).join('\n');
  useEffect(() => {
    if (!seen.current) { seen.current = new Set(state.answers.map((a) => a.id)); return; }
    const fresh = answers.find((a) => !seen.current!.has(a.id));
    for (const a of state.answers) seen.current.add(a.id);
    if (fresh) setPlace((p) => lead(p, { answer: fresh.id, one: true }));
  }, [answerIds]);

  const marked = useMemo(() => {
    if (kind) return marksFor(pointers.map((p) => ({ ...p, itemId: plain(p.itemId, rootId) })), ordered ? current : -1, located.chains, board, kind === 'answer' ? 'answer' : 'step', ordered);
    const marks = new Map<string, BoardMark>();
    if (board && found.text) {
      const cards = cardsOn(board);
      for (const hit of found.hits) if (hit.card && cards.has(hit.card.id)) marks.set(hit.card.id, { tone: 'hit' });
    }
    return { marks, links: undefined };
  }, [kind, pointers, current, ordered, located, board, found, rootId]);
  const labels = useMemo(() => new Map(pointers.map((p) => [p.itemId, memory.names.get(plain(p.itemId, rootId)) ?? p.itemId])), [pointers, located, board]);

  // ---- asking ----
  const [asking, setAsking] = useState(false);
  const [askError, setAskError] = useState('');
  const [draft, setDraft] = useState('');
  const [named, setNamed] = useState<string[]>([]);
  // Technical detail is a choice of the person on this browser. The words of the board follow it before anything is drawn.
  const [technical, setTechnical] = useState(() => persist<boolean>(TECHNICAL, false) === true);
  setTechnicalWords(technical);
  const [silent, setSilent] = useState('');
  const agent = s.chatAgents?.get(state.agentId);
  const chatId = agent?.state === 'failed' || agent?.state === 'stopped' ? '' : state.chatId;
  const account = useAccount(s, scope, info.runnerId, info.runnerName, place.chat && !chatId);
  // Without a named item, a question is about what the person looks at: the selected item, or the open board.
  const looking = place.item || place.focus;
  const aboutIds = named.length ? named : looking && silent !== looking ? [looking] : [];
  const about: About[] = aboutIds.map((id) => ({ id, label: memory.names.get(id) ?? id }));
  const send = async (text: string, choice?: AccountChoice): Promise<boolean> => {
    setAsking(true); setAskError('');
    try {
      await askArchitecture(scope, { repositoryId, text, itemIds: aboutIds, graphId, ...choice });
      if (!alive.current) return true;
      setDraft(''); setNamed([]);
      setPlace((p) => ({ ...p, chat: true }));
      return true;
    } catch (e) {
      if (alive.current) setAskError(reason(e));
      return false;
    } finally {
      if (alive.current) setAsking(false);
    }
  };
  const ask = (text: string): Promise<boolean> | boolean => {
    if (chatId) return send(text);
    // The first question needs an account. The panel beside the board asks for it and keeps the question.
    setDraft(text); setAskError('');
    setPlace((p) => ({ ...p, chat: true }));
    return true;
  };

  // ---- corrections and export ----
  const [saving, setSaving] = useState(false);
  const [correctError, setCorrectError] = useState<string | null>(null);
  const changed = (call: Promise<unknown>) => {
    setSaving(true); setCorrectError(null);
    call.then(() => { if (alive.current) setRevision((n) => n + 1); }, (e) => { if (alive.current) setCorrectError(reason(e)); })
      .finally(() => { if (alive.current) setSaving(false); });
  };
  const correct = (correction: CorrectionDraft) => changed(saveCorrection(scope, repositoryId, correction));
  const uncorrect = (id: string) => changed(removeCorrection(scope, repositoryId, id));
  // A traced path, the walkthrough of a screen or a walkthrough answer is kept as a flow of the graph, and the strip plays it.
  const saveFlow = (title: string, steps: readonly { itemId: string; note: string }[]) => changed(saveCorrection(scope, repositoryId, {
    kind: ArchitectureCorrectionKind.SAVE_FLOW, itemId: steps[0]!.itemId, text: title, steps: steps.map((s) => ({ itemId: s.itemId, note: s.note })),
  }).then((saved) => {
    if (saved && alive.current) setPlace((p) => ({ ...p, flow: 'saved:' + saved.id, answer: '', traceFrom: '', traceTo: '' }));
  }));
  // A step of a flow and a stop of the tour are edited by a correction of the newest graph, which every later build draws
  // again. A second edit of the same step replaces the first, and keeps the item that the step showed before both. A flow
  // that the person saved changes by saving its own correction again.
  const corrections = graph?.corrections ?? [];
  const lostEdits = (kind: ArchitectureCorrectionKind, flowId = '') =>
    corrections.filter((c) => c.kind === kind && !c.applied && (kind !== ArchitectureCorrectionKind.EDIT_FLOW_STEP || c.flowId === flowId)).length;
  const stepEditing = (playing: ArchitectureFlow | undefined, index: number): Editing | undefined => {
    const step = playing?.steps[index];
    if (!playing || !step || earlier || place.flow === TRACED) return undefined;
    const base = { saving, error: correctError, targets, onTargetQuery, lost: lostEdits(ArchitectureCorrectionKind.EDIT_FLOW_STEP, playing.id) };
    if (playing.origin === 'person') {
      const saved = corrections.find((c) => c.id === playing.correctionId && c.kind === ArchitectureCorrectionKind.SAVE_FLOW);
      if (!saved) return undefined;
      // The steps of the correction match the drawn steps while none was left out.
      const kept = playing.droppedSteps ? playing.steps.map((s) => ({ itemId: s.itemId, note: s.note })) : saved.steps.map((s) => ({ itemId: s.itemId, note: s.note }));
      return { ...base, lost: 0, onSave: ({ note, item }) => {
        const steps = kept.map((s, i) => (i === index ? { itemId: item?.id ?? s.itemId, note } : s));
        changed(saveCorrection(scope, repositoryId, { id: saved.id, kind: ArchitectureCorrectionKind.SAVE_FLOW, itemId: steps[0]!.itemId, text: saved.text, steps }));
      } };
    }
    // A walkthrough that the page made for a screen without one is not a flow of the server.
    if (playing.origin === 'screen' && !screenFlows.get(playing.id)?.screen.walkthrough) return undefined;
    const earlierEdit = step.correctionId ? corrections.find((c) => c.id === step.correctionId) : undefined;
    return { ...base,
      onUndo: earlierEdit ? () => uncorrect(earlierEdit.id) : undefined,
      onSave: ({ note, item }) => correct({ id: earlierEdit?.id, kind: ArchitectureCorrectionKind.EDIT_FLOW_STEP, flowId: playing.id, step: index,
        itemId: earlierEdit?.itemId ?? step.itemId, toItemId: item?.id ?? step.itemId, text: note }) };
  };
  const stopEditing = (index: number): Editing | undefined => {
    const stop = tour[index];
    if (!stop || earlier) return undefined;
    const earlierEdit = stop.correctionId ? corrections.find((c) => c.id === stop.correctionId) : undefined;
    return { saving, error: correctError, lost: lostEdits(ArchitectureCorrectionKind.EDIT_TOUR_STOP),
      onUndo: earlierEdit ? () => uncorrect(earlierEdit.id) : undefined,
      onSave: ({ title, note }) => correct({ id: earlierEdit?.id, kind: ArchitectureCorrectionKind.EDIT_TOUR_STOP, itemId: earlierEdit?.itemId ?? stop.itemId,
        step: index, title, text: note }) };
  };
  const [exporting, setExporting] = useState(false);
  const [choosingPage, setChoosingPage] = useState<ExportKind | ''>('');
  const exportAs = (format: ArchitectureExportFormat, fallback: string, contents?: ExportContents) => {
    setExporting(true);
    exportArchitecture(scope, graphId, format, undefined, contents).then((file) => { download(file, fallback); if (alive.current) setChoosingPage(''); }, (e) => { if (alive.current) setNotice(reason(e)); })
      .finally(() => { if (alive.current) setExporting(false); });
  };

  // A source link names the address of this place, so that the Files page can offer the way back to it.
  const openSource = (path: string, line: number) => {
    const here = parseRoute();
    const query = here.query.toString();
    go(sourcePath(repositoryId, info.checkout, path, line, query ? `${here.path}?${query}` : here.path));
  };
  // The question names the items, at most 12, and gets the focus. Without items it is about the open board.
  const askAbout = (ids: readonly string[]) => {
    if (ids.length) setNamed((list) => [...list, ...ids.filter((id) => !list.includes(id))].slice(-12));
    focusAsk.current = true;
    setPlace((p) => (p.chat ? p : { ...p, chat: true }));
  };
  const openList = (name: PanelName | '') => setPlace((p) => ({ ...p, list: p.list === name ? '' : name }));
  // A list stays beside the board on a wide page. On a tight page it gives its room to what the person asked to see.
  const pick = (id: string) => {
    if (tight) setPlace((p) => ({ ...p, list: '' }));
    void showItem(id, true);
  };
  const play = (flowId: string, one = false) => setPlace((p) => ({ ...lead(p, { flow: flowId, one }), list: tight ? '' : p.list }));
  const trace = (from: string, to: string) => setPlace((p) => ({ ...lead(p, { flow: TRACED, traceFrom: from, traceTo: to }), list: tight ? '' : p.list }));
  const step = (index: number) => setPlace((p) => (kind === 'tour' ? { ...p, tour: index } : { ...p, step: index }));
  const close = () => setPlace(settle);
  const back = place.was ? () => setPlace(goBack) : undefined;
  // A flow and an answer can show all their items on one focused board, or move across the usual boards.
  const canFocus = (kind === 'flow' && place.flow !== TRACED) || kind === 'answer';
  // A phone folds every card of the dock to one line. A tight page folds an answer, whose items, evidence and next
  // questions would otherwise cover much of the map.
  const stepper = { index: current, total: pointers.length, onStep: step, onClose: close, onBack: back, compact: narrow || (tight && kind === 'answer'),
    one: canFocus ? place.one : undefined, onOne: canFocus ? () => setPlace((p) => ({ ...p, one: !p.one })) : undefined };
  const up = () => {
    const above = board ? chainOf(plain(board.focus?.id ?? '', rootId), board.breadcrumbs, rootId) : memory.trails.get(place.focus) ?? [];
    if (place.focus) setPlace((p) => moveTo(p, boardOf(above)), true);
  };

  const running = jobRunning(state.job);
  // ---- the blueprint: a new one beside the scanned map, a change, and Undo ----
  const [form, setForm] = useState<'' | 'new' | 'change' | 'review'>('');
  // A current review marks the planned cards that its findings name. A stale review marks none.
  const reviewFindings = useMemo(() => reviewByCard(blueprint?.review), [blueprint?.review]);
  const reviewed = useMemo(() => new Map([...reviewFindings].map(([id, list]) => [id, list.length])), [reviewFindings]);
  const [analysing, setAnalysing] = useState(false);
  const [undoing, setUndoing] = useState(false);
  useEffect(() => { if (running) setForm(''); }, [running]);
  const undo = () => {
    if (!blueprint || undoing) return;
    setUndoing(true);
    undoBlueprint(scope, repositoryId, blueprint.version).then(() => undefined, (e) => { if (alive.current) setNotice(reason(e)); })
      .finally(() => { if (alive.current) setUndoing(false); });
  };
  // The request names the planned parts inside the part, from the board of the part, and the findings of the review of the
  // blueprint about it, marked as stale when the review read an older version.
  const buildThis = async (picked: ArchitectureItem): Promise<boolean> => {
    const card = picked.card;
    if (!card) return false;
    let children: ArchitectureCard[] = [];
    if (card.children > 0) {
      try { children = (await reader.board({ itemId: card.id, page: 0, hiddenKinds: [], hiddenStatuses: [] })).cards; } catch { /* The request is copied without them. */ }
    }
    return copyText(buildRequest(info.title, picked, children, blueprint?.review, blueprint?.version ?? 0)).then(() => true, () => false);
  };
  const flows = useMemo(() => (graph?.flows ?? []).map((f) => ({ id: f.id, title: f.title })), [graph]);
  // A board opened from a combined view of several repositories keeps that view in its address, and leads back to it.
  const combined = planned ? null : combinedOf(route.query);
  const backTo = combined?.ids.includes(repositoryId) ? combined : null;
  const slot = inColumn ? sideSlot() : null;
  // Under a shell that shows the column, the conversation waits for it rather than opening beside the board for a moment.
  const waiting = inColumn && !slot && sideSlotHeld();
  // The tools are a rail of icons on the map. Each one says its name on hover. The conversation with the Architecture
  // agent comes first.
  const sep = (key: string) => <span key={key} class="archb-rail-sep" aria-hidden="true" />;
  const askLabel = place.chat ? t('architecture.ask.hide_chat') : t('architecture.ask.title');
  const tourLabel = tour.length ? t('architecture.tour.start_here') : t('architecture.tour.none');
  const planLabel = planned ? t('architecture.blueprint.show_map') : hasBlueprint ? t('architecture.blueprint.show_blueprint') : t('architecture.blueprint.plan');
  const focusLabel = focus ? t('architecture.toolbar.leave_focus') : t('architecture.toolbar.focus');
  const toolbar = <>
    {!planned && <button type="button" class="btn arch-tool primary" data-arch-ask aria-pressed={place.chat} data-tip={askLabel}
      onClick={() => setPlace((p) => ({ ...p, chat: !p.chat }))}>
      <Icon name="message-square" size={14} /><span>{askLabel}</span>
    </button>}
    {!planned && sep('ask')}
    {backTo && <button type="button" class="btn sm arch-tool" data-combined-back data-tip={t('architecture.system.back', { names: backTo.ids.map((id) => s.repos.find((repo) => repo.id === id)?.name ?? id).join(' + ') })} onClick={() => go(combinedAddress(backTo))}>
      <Icon name="arrow-left" size={14} /><span>{t('architecture.system.back', { names: backTo.ids.map((id) => s.repos.find((repo) => repo.id === id)?.name ?? id).join(' + ') })}</span>
    </button>}
    <SearchBox compact hits={found.hits} total={found.total} busy={searching} onQuery={onQuery}
      onPick={(hit) => { if (hit.card) setPlace((p) => ({ ...moveTo(p, plain(hit.boardId, rootId), hit.card!.id), chat: p.chat && !!slot }), true); }} />
    <FilterMenu hiddenKinds={place.hiddenKinds} hiddenStatuses={place.hiddenStatuses} technical={technical}
      onTechnical={(on) => { remember(TECHNICAL, on); setTechnical(on); }}
      onHiddenKinds={(next) => setPlace((p) => ({ ...p, page: 0, hiddenKinds: [...next].sort((a, b) => a - b) }))}
      onHiddenStatuses={(next) => setPlace((p) => ({ ...p, page: 0, hiddenStatuses: [...next].sort((a, b) => a - b) }))} />
    {sep('find')}
    <button type="button" class="btn arch-tool" aria-pressed={kind === 'tour'} disabled={!tour.length} data-tip={tourLabel}
      onClick={() => { markToured(repositoryId); setPlace((p) => (p.tour >= 0 ? settle(p) : lead(p, { tour: 0 }))); }}>
      <Icon name="milestone" size={14} /><span>{t('architecture.tour.start_here')}</span>
    </button>
    <button type="button" class="btn arch-tool" aria-pressed={place.list === 'flows'} data-tip={t('architecture.lists.flows')} onClick={() => openList('flows')}>
      <Icon name="route" size={14} /><span>{t('architecture.lists.flows')}</span>
    </button>
    <Menu class="btn arch-tool" label={t('architecture.lists.menu')} tip={t('architecture.lists.menu')} side="right" trigger={<><Icon name="list-tree" size={14} /><span>{t('architecture.lists.menu')}</span></>}
      items={LISTS.filter((name) => name !== 'flows').map((name) => ({
        id: name, icon: LIST_ICONS[name], label: listTitle(name), checked: place.list === name,
        sub: listCount(name, graph, state.history) || undefined, onSelect: () => openList(name),
      }))} />
    {sep('read')}
    {planned
      ? hasMap && <button type="button" class="btn arch-tool" data-tip={planLabel} onClick={() => showPlan(false)}><Icon name="network" size={14} /><span>{planLabel}</span></button>
      : <button type="button" class="btn arch-tool" aria-expanded={hasBlueprint ? undefined : form === 'new'} disabled={!hasBlueprint && running} data-tip={planLabel}
          onClick={() => (hasBlueprint ? showPlan(true) : setForm(form === 'new' ? '' : 'new'))}>
          <Icon name="pencil-ruler" size={14} /><span>{planLabel}</span>
        </button>}
    {!planned && <Menu class="btn arch-tool" label={t('architecture.export.menu')} tip={t('architecture.export.menu')} side="right" disabled={exporting} trigger={<><Icon name="download" size={14} /><span>{t('architecture.export.menu')}</span></>}
      items={[
        { id: 'json', icon: 'file-code', label: t('architecture.export.json'), hint: t('architecture.export.json_hint'), onSelect: () => (availableParts(graph).recentWork ? setChoosingPage('json') : exportAs(ArchitectureExportFormat.JSON, 'architecture.json')) },
        { id: 'markdown', icon: 'file-text', label: t('architecture.export.markdown'), hint: t('architecture.export.markdown_hint'), onSelect: () => exportAs(ArchitectureExportFormat.MARKDOWN, 'architecture.md') },
        { id: 'page', icon: 'monitor', label: t('architecture.export.page'), hint: t('architecture.export.page_hint'), onSelect: () => setChoosingPage('page') },
        { sep: true },
        { id: 'agents', icon: 'bot', label: t('architecture.export.agents'), hint: t('architecture.export.agents_hint'), checked: state.mapForAgents,
          onSelect: () => void setMapForAgents(scope, repositoryId, !state.mapForAgents).catch((e) => { if (alive.current) setNotice(reason(e)); }) },
      ]} />}
    {!planned && <ViewWithMenu others={others} chosen={[]} onChange={onViewWith} />}
    {sep('view')}
    <button type="button" class="btn icon arch-tool" aria-pressed={focus} aria-label={focusLabel} data-tip={focusLabel}
      onClick={() => update((st) => { st.ui.focus = !st.ui.focus; })}>
      <Icon name={focus ? 'minimize-2' : 'maximize-2'} size={14} />
    </button>
  </>;

  // The conversation opens in the column beside the views while the shell gives it one. Otherwise the newest action wins
  // the place beside the board: the conversation, then a link, then an item.
  // On a narrow page the conversation covers the board instead, because a conversation needs more room than a sheet.
  const chat = place.chat && !planned
    ? <ChatPanel s={s} scope={scope} repositoryId={repositoryId} chatId={chatId} runnerName={info.runnerName} account={account} draft={draft}
        busy={asking} error={askError} onFirst={(text) => void send(text, account.choice)} onClose={() => setPlace((p) => ({ ...p, chat: false }))}
        about={about} onAsk={ask} onForget={(id) => { if (named.includes(id)) setNamed(named.filter((x) => x !== id)); else setSilent(id); }} />
    : null;
  const side = chat && !narrow && !slot && !waiting ? chat
    : place.from && place.to
      ? <ConnectionPanel connection={connection} loading={connectionBusy} page={connectionPage} pageSize={50} saving={saving}
          onOpenSource={openSource} onNavigate={(id) => void showItem(id, true)} onPage={setConnectionPage} onAsk={askAbout}
          {...(!planned && { onHide: (from: string, to: string) => correct({ kind: ArchitectureCorrectionKind.HIDE_LINK, itemId: from, toItemId: to }) })}
          onClose={() => setPlace((p) => ({ ...p, from: '', to: '' }))} />
      : place.item
        ? <ItemPanel item={item && plain(item.card?.id ?? '', rootId) === place.item ? item : null} loading={itemBusy} flows={flows}
            screens={screensOf(graph?.screens ?? [], place.item, rootId)}
            targets={targets} onTargetQuery={onTargetQuery} saving={saving} error={correctError}
            onNavigate={(id) => void showItem(id, true)} onOpenSource={openSource}
            onAsk={(id) => askAbout([id])}
            onTrace={trace} onCorrect={correct} onRemoveCorrection={uncorrect} onFlow={play}
            onScreen={(screen) => play(screenFlow(screen).id, true)}
            {...(planned && { onBuild: buildThis, review: blueprint?.review?.stale ? [] : findingsFor(blueprint?.review, item?.card?.id ?? '') })}
            onClose={() => setPlace((p) => ({ ...p, item: '' }))} />
        : null;

  // The guide of a tour, a flow, a finding or an answer is a card over the bottom left of the map.
  const dock = <>
    {kind === 'tour' && <TourStrip stops={tour} onItem={(id) => void showItem(id, true)} onFlow={(id) => play(id)} {...stepper} edit={stopEditing(current)}
      next={graph?.flows.find((f) => f.steps.some((one) => one.crossesProcess)) ?? graph?.flows[0]} />}
    {kind === 'flow' && <FlowStrip flow={flow!} onItem={(id) => void showItem(id, true)} onOpenSource={openSource} saving={saving} {...stepper} edit={stepEditing(flow, current)}
      onSave={(flow!.origin === 'traced' || flow!.origin === 'screen') && flow!.steps.length >= 2 ? (title) => saveFlow(title, flow!.steps) : undefined}
      onForget={flow!.correctionId ? () => { uncorrect(flow!.correctionId); close(); } : undefined} />}
    {kind === 'finding' && <FindingStrip finding={finding!} labels={labels} onItem={(id) => void showItem(id, true)} onOpenSource={openSource} {...stepper}
      onCopy={() => copyText(fixRequest(finding!, (id) => memory.names.get(plain(id, rootId)) ?? id)).then(() => true, () => false)} />}
    {kind === 'answer' && <AnswerStrip answer={answer!} answers={answers} labels={labels} whole={place.list === WHOLE_ANSWER}
      onWhole={() => openList(WHOLE_ANSWER)} onAnswer={(id) => setPlace((p) => lead(p, { answer: id, one: true }))} onItem={(id) => void showItem(id, true)}
      onFollowUp={(question) => void ask(question)} saving={saving} {...stepper}
      onSave={answer!.walkthrough && answer!.items.length >= 2 ? (title) => saveFlow(title, answer!.items) : undefined} />}
    {!kind && place.flow === TRACED && <NoteStrip busy={traced.busy} onClose={close} onBack={back}
      text={traced.busy || traced.key !== traceKey ? t('architecture.trace.tracing') : traced.error || t('architecture.trace.no_path', {
        from: memory.names.get(place.traceFrom) ?? place.traceFrom, to: memory.names.get(place.traceTo) ?? place.traceTo })} />}
    {!kind && guided(place) && place.flow !== TRACED && graph && <NoteStrip onClose={close} onBack={back} text={t('architecture.notice.guide_gone')} />}
    {!kind && place.recent && graph && <NoteStrip icon="file-diff" label={t('architecture.changes.board')} onClose={close} onBack={back}
      text={t('architecture.changes.on_board', { count: oneIds.length })} />}
  </>;

  return <div class="arch-graph" ref={root} data-narrow={narrow || undefined} data-guide={kind || undefined}>
    {blueprint && <div class="arch-fresh arch-plan-strip" role="group" aria-label={t('architecture.blueprint.strip')}>
      <div class="arch-strip-row">
        <Icon name="pencil-ruler" size={14} />
        <p class="arch-strip-text">
          <strong>{t('architecture.blueprint.version', { version: blueprint.version })}</strong>
          {blueprint.specificationPath && ' · ' + t('architecture.blueprint.from_path', { path: blueprint.specificationPath })}
          {blueprint.change && ' · ' + blueprint.change}
        </p>
        <button type="button" class="btn sm" aria-expanded={form === 'change'} disabled={running} onClick={() => setForm(form === 'change' ? '' : 'change')}>
          <Icon name="pencil" size={12} />{t('architecture.blueprint.change_button')}
        </button>
        {onReview && <button type="button" class="btn sm" aria-expanded={form === 'review'} disabled={running} onClick={() => setForm(form === 'review' ? '' : 'review')}>
          <Icon name="list-checks" size={12} />{t('architecture.review.button')}
        </button>}
        {blueprint.undoAvailable && <button type="button" class="btn sm" disabled={running || undoing} onClick={undo}>
          <Icon name="undo-2" size={12} />{t('architecture.blueprint.undo')}
        </button>}
        {!hasMap && <button type="button" class="btn sm" aria-expanded={form === 'new'} disabled={running || starting} onClick={() => setForm(form === 'new' ? '' : 'new')}>
          <Icon name="pencil-ruler" size={12} />{t('architecture.blueprint.plan_again')}
        </button>}
        {!hasMap && <button type="button" class="btn sm" aria-expanded={analysing} disabled={running || starting} onClick={() => setAnalysing(!analysing)}>
          <Icon name="network" size={12} />{t('architecture.blueprint.analyse')}
        </button>}
      </div>
    </div>}
    {analysing && !hasMap && !running && <StartPanel s={s} scope={scope} repositoryId={repositoryId} busy={starting} error={jobError} onStart={onStart} />}
    {blueprint?.review && <ReviewPanel review={blueprint.review} version={blueprint.version} onPick={(id) => void showItem(id, true)} />}
    {form && <BlueprintPanel key={form} s={s} scope={scope} repositoryId={repositoryId} mode={form} busy={starting || running} error={planError}
      onStart={form === 'review' && onReview ? onReview : onPlan} onClose={() => setForm('')} />}
    <JobStrip job={state.job} busy={starting || running} cancelling={cancelling} error={jobError} notice={jobNotice} onCancel={onCancel} onStart={onStart} />
    {notice && <p class="arch-strip info" role="status">
      <Icon name="info" size={14} /><span class="arch-strip-text">{notice}</span>
      <button type="button" class="btn sm ghost icon" aria-label={t('architecture.words.dismiss')} onClick={() => setNotice('')}><Icon name="x" size={13} /></button>
    </p>}
    {choosingPage && <ExportPageDialog key={choosingPage} kind={choosingPage} graph={graph} busy={exporting} onClose={() => setChoosingPage('')}
      onExport={(contents) => (choosingPage === 'json'
        ? exportAs(ArchitectureExportFormat.JSON, 'architecture.json', contents)
        : exportAs(ArchitectureExportFormat.HTML, 'architecture.html', contents))} />}
    <div class="arch-body">
      {chat && narrow && <div class="arch-cover">{chat}</div>}
      {place.list === WHOLE_ANSWER && answer && !(chat && narrow) && <WholeAnswer answer={answer} labels={labels} index={answer.walkthrough ? current : -1}
        onStep={(index) => { step(index); if (narrow) openList(''); }} onItem={pick}
        onChat={() => setPlace((p) => ({ ...p, chat: true, list: narrow ? '' : p.list }))} onClose={() => openList('')}
        onFollowUp={(question) => void ask(question)} />}
      {place.list && place.list !== WHOLE_ANSWER && !(chat && narrow) && <ListPanel name={place.list} graph={graph} error={graphError} graphId={graphId} history={[newest, ...state.history.filter((g) => g.id !== newest.id)]}
        playing={place.flow} search={searchItems} saving={saving} names={memory.names} onPick={pick} onFlow={play} onTrace={trace}
        onGraph={(id) => setPlace((p) => ({ ...settle(p), graph: id, list: tight ? '' : p.list }))} onOpenSource={openSource}
        onRemoveCorrection={uncorrect} onRetry={() => setGraphTurn((n) => n + 1)} onClose={() => openList('')}
        onDismiss={(finding) => correct({ kind: ArchitectureCorrectionKind.DISMISS, itemId: finding.itemIds[0]!, text: finding.id })}
        onShowFinding={(finding) => setPlace((p) => ({ ...lead(p, { finding: finding.id }), list: tight ? '' : p.list }))}
        highlights={place.highlights} onHighlights={(on) => setPlace((p) => ({ ...p, highlights: on }))}
        onRecentBoard={() => setPlace((p) => ({ ...lead(p, { recent: true }), list: tight ? '' : p.list }))} />}
      <div class="arch-board"><BoardShell panel={side}>
        <BoardView board={board} selected={place.item || null} selectedLink={place.from && place.to ? { from: place.from, to: place.to } : null}
          marks={marked.marks} {...(marked.links && { markedLinks: marked.links })} {...(planned && { reviewed })} dimUnmarked={!!kind} busy={boardBusy} toolbar={toolbar} dock={dock}
          head={<GraphHead s={s} scope={scope} repositoryId={repositoryId} graph={info} freshness={state.freshness} earlier={!!earlier} busy={starting} running={running}
            onStart={onStart} onNewest={() => setPlace((p) => ({ ...p, graph: '' }))} title={info.title || t('architecture.title')} summary={info.summary} planned={planned} job={state.job} />}
          highlights={place.highlights} changeNotes={place.recent && oneIds.length > 0}
          empty={boardError ? <span role="alert">{boardError} <button type="button" class="link" onClick={() => setBoardTurn((n) => n + 1)}>{t('action_runs.retry')}</button></span> : undefined}
          onSelect={(id) => setPlace((p) => ({ ...p, item: id ? plain(id, rootId) : '', from: '', to: '', chat: id && !slot ? false : p.chat }))}
          onOpen={(id) => setPlace((p) => moveTo(p, plain(id, rootId)), true)}
          onUp={up}
          onLink={(from, to) => setPlace((p) => ({ ...p, from, to, item: '', chat: p.chat && !!slot }))}
          onPage={(page) => setPlace((p) => ({ ...p, page }))}
          onCrumb={(id) => setPlace((p) => moveTo(p, plain(id, rootId)), true)} onAsk={askAbout} onOpenSource={openSource} />
      </BoardShell></div>
    </div>
    {boardError && board && <p class="arch-strip error" role="alert">{boardError}{' '}
      <button type="button" class="link" onClick={() => setBoardTurn((n) => n + 1)}>{t('action_runs.retry')}</button></p>}
    {slot && chat && createPortal(chat, slot)}
  </div>;
}
