// What the Architecture page decides from its data, without drawing anything.
//
// The functions here take the state of the server and the place of the person, and answer one question each:
// which view the page shows, what a failure says, where an item sits in the graph, and which cards a tour, a flow or
// an answer marks on the board that is open.
import { create } from '@bufbuild/protobuf';
import {
  ArchitectureAnalysis, ArchitectureFlowSchema, ArchitectureBasis, ArchitectureFailureKind, ArchitectureJobStage, ArchitectureJobState, ArchitectureLinkKind,
  type ArchitectureAnswer, type ArchitectureBoard, type ArchitectureCrumb, type ArchitectureEstimate, type ArchitectureFlow,
  type ArchitectureFlowStep, type ArchitectureFreshness, type ArchitectureGraphInfo, type ArchitectureJob, type ArchitectureState, type ArchitectureEvidence, type ArchitectureFinding, type ArchitectureScreen,
  type ArchitectureChange, type ArchitectureGraph, type ArchitectureWork,
} from '@lgtm/api/architecture';
import { formatTokens, formatUsd } from '../../server/usage';
import { t } from '../../texts';
import { linkKey, type BoardMark } from './board/types';

// ---- recent work -------------------------------------------------------------------------------------------

/** One group of the recent changes: the changes that one task explains, or the other changes when `work` is absent. */
export interface WorkGroup { work?: ArchitectureWork; changes: ArchitectureChange[] }

/**
 * The recent changes grouped by the task that explains them, in the order of the recent work, which puts the task of the
 * newest commit first. The changes that no task explains come last, as the other changes.
 */
export function workGroups(graph: ArchitectureGraph): WorkGroup[] {
  const groups: WorkGroup[] = graph.recentWork.map((work) => ({ work, changes: graph.recentChanges.filter((c) => c.taskId === work.taskId) }));
  const known = new Set(graph.recentWork.map((work) => work.taskId));
  const other = graph.recentChanges.filter((c) => !c.taskId || !known.has(c.taskId));
  return [...groups.filter((g) => g.changes.length > 0), ...(other.length ? [{ changes: other }] : [])];
}

/** The items of the Recent work board: the changed files that the graph holds, grouped by task, at most `limit`. */
export function recentBoardIds(graph: ArchitectureGraph | undefined, limit: number): string[] {
  if (!graph) return [];
  const ids = workGroups(graph).flatMap((group) => group.changes.map((change) => change.itemId).filter(Boolean));
  return [...new Set(ids)].slice(0, limit);
}

// ---- which view ------------------------------------------------------------------------------------------

/**
 * The view of the page.
 * `loading` waits for the first state. `start` offers a first analysis. `running` shows a first analysis at work.
 * `ended` shows a first analysis that failed or was cancelled. `graph` shows a saved graph, whatever its job does.
 */
export type Phase = 'loading' | 'start' | 'running' | 'ended' | 'graph';

export function phaseOf(state: ArchitectureState | undefined): Phase {
  if (!state) return 'loading';
  if (state.graph) return 'graph';
  const job = state.job;
  if (job?.state === ArchitectureJobState.RUNNING) return 'running';
  if (job?.state === ArchitectureJobState.FAILED || job?.state === ArchitectureJobState.CANCELLED) return 'ended';
  return 'start';
}

/** True when the last job of the state ended without a graph of its own. */
export const jobEndedBadly = (job: ArchitectureJob | undefined): boolean =>
  job?.state === ArchitectureJobState.FAILED || job?.state === ArchitectureJobState.CANCELLED;

// ---- the words of a job ----------------------------------------------------------------------------------

/** What a running job does, by its step. */
export function stageWord(stage: ArchitectureJobStage): string {
  switch (stage) {
    case ArchitectureJobStage.SCANNING: return t('architecture.job.stage_scanning');
    case ArchitectureJobStage.TRANSFERRING: return t('architecture.job.stage_transferring');
    case ArchitectureJobStage.PLANNING: return t('architecture.job.stage_planning');
    case ArchitectureJobStage.BUILDING: return t('architecture.job.stage_building');
    case ArchitectureJobStage.DESCRIBING: return t('architecture.job.stage_describing');
    default: return t('architecture.job.stage_starting');
  }
}

/** Why a job ended without a graph: one sentence by its kind, and the sentence of the server after it. */
export function failureText(job: ArchitectureJob): string {
  // A job that was cancelled after it saved its graph keeps the graph and the descriptions so far.
  if (job.state === ArchitectureJobState.CANCELLED) return t(job.graphId ? 'architecture.job.title_cancelled' : 'architecture.job.cancelled');
  const kind = (() => {
    switch (job.failure) {
      case ArchitectureFailureKind.RUNNER_OFFLINE: return t('architecture.job.failed_runner_offline', { runner: job.runnerName || t('architecture.words.the_runner') });
      case ArchitectureFailureKind.SCAN: return t('architecture.job.failed_scan');
      case ArchitectureFailureKind.TOO_LARGE: return t('architecture.job.failed_too_large');
      case ArchitectureFailureKind.AGENT: return t('architecture.job.failed_agent');
      case ArchitectureFailureKind.INTERRUPTED: return t('architecture.job.failed_interrupted');
      default: return t('architecture.job.failed_other');
    }
  })();
  const detail = job.failureSentence.trim();
  return detail && detail !== kind ? `${kind} ${detail}` : kind;
}

/** How far the scan is, as a share from 0 to 1. Null when the job has not counted its files yet. */
export function scanShare(job: ArchitectureJob): number | null {
  if (!job.filesTotal) return null;
  return Math.min(1, job.filesDone / job.filesTotal);
}

/** The cost of a job so far. A job without an agent costs nothing, and a job with unpriced tokens says so. */
export function costText(job: ArchitectureJob): string {
  if (!job.useAgent) return t('architecture.job.cost_none');
  const tokens = formatTokens(job.tokens);
  if (!job.priced) return t('architecture.job.cost_not_priced', { tokens });
  return t('architecture.job.cost_priced', { tokens, cost: formatUsd(job.estimatedUsdMicros) });
}

/** How long the scan is expected to take, as one range with one unit. */
export function scanTimeText(estimate: ArchitectureEstimate): string {
  const low = estimate.scanSecondsLow, high = Math.max(estimate.scanSecondsHigh, low);
  if (high >= 90) {
    const a = Math.max(1, Math.round(low / 60)), b = Math.round(high / 60);
    return a === b ? t('architecture.words.minutes', { count: b }) : t('architecture.words.minutes_range', { low: a, high: b });
  }
  return low === high ? t('architecture.words.seconds', { count: high }) : t('architecture.words.seconds_range', { low, high });
}

/** How long the agent step is expected to take, as one range in minutes. */
export function agentTimeText(estimate: ArchitectureEstimate): string {
  const low = estimate.agentMinutesLow, high = Math.max(estimate.agentMinutesHigh, low);
  return low === high ? t('architecture.words.minutes', { count: high }) : t('architecture.words.minutes_range', { low, high });
}

/** A commit in the short form that the product shows. */
export const shortRevision = (revision: string): string => revision.slice(0, 8);

// ---- how far the agent got ------------------------------------------------------------------------------

/**
 * How far the agent got with a graph. A graph saved before the server recorded it has no analysis, and its flag of
 * the agent's review decides, as it did then.
 */
export function analysisOf(graph: ArchitectureGraphInfo): ArchitectureAnalysis {
  if (graph.analysis !== ArchitectureAnalysis.UNSPECIFIED) return graph.analysis;
  return graph.agentReviewed ? ArchitectureAnalysis.COMPLETE : ArchitectureAnalysis.SCAN_ONLY;
}

/** The line of the freshness strip that says who drew the boundaries. */
function analysisLine(graph: ArchitectureGraphInfo): string {
  switch (analysisOf(graph)) {
    case ArchitectureAnalysis.COMPLETE: return t('architecture.fresh.agent_reviewed');
    case ArchitectureAnalysis.PARTIAL: return graph.descriptionsRequired
      ? t('architecture.fresh.partial_counts', { done: graph.descriptionsDone, total: graph.descriptionsRequired })
      : t('architecture.fresh.partial');
    default: return t('architecture.fresh.folders_only');
  }
}

/** The strip of a graph whose analysis is incomplete: what is there, and why the rest is missing. Null when nothing is missing. */
export interface IncompleteView { title: string; sentence: string }

export function incompleteView(graph: ArchitectureGraphInfo): IncompleteView | null {
  const analysis = analysisOf(graph);
  if (analysis !== ArchitectureAnalysis.PARTIAL && analysis !== ArchitectureAnalysis.FOLDERS) return null;
  return {
    title: analysis === ArchitectureAnalysis.FOLDERS ? t('architecture.analysis.folders_title') : t('architecture.analysis.partial_title'),
    sentence: graph.incompleteSentence.trim(),
  };
}

// ---- freshness -------------------------------------------------------------------------------------------

/** What the strip above the board says about the graph and its checkout. */
export interface FreshnessView {
  /** `fresh` matches the checkout. `stale` needs a refresh. `offline` could not be compared. `unknown` was never compared. */
  tone: 'fresh' | 'stale' | 'offline' | 'unknown';
  /** The sentences of the strip, in reading order. */
  lines: string[];
  /** Some of the changed paths. */
  paths: string[];
}

export function freshnessView(graph: ArchitectureGraphInfo, freshness: ArchitectureFreshness | undefined): FreshnessView {
  const lines: string[] = [];
  const revision = shortRevision(graph.revision) || t('architecture.fresh.no_revision');
  lines.push(graph.branch
    ? t('architecture.fresh.drawn_from_branch', { revision, branch: graph.branch })
    : t('architecture.fresh.drawn_from', { revision }));
  if (graph.dirty) lines.push(t('architecture.fresh.dirty', { count: graph.dirtyFiles }));
  lines.push(analysisLine(graph));
  const client = graph.runnerName || t('architecture.words.the_runner');
  let tone: FreshnessView['tone'] = 'unknown';
  if (!freshness) lines.push(t('architecture.fresh.not_compared'));
  else if (!freshness.runnerOnline || !freshness.checked) {
    tone = 'offline';
    lines.push(t('architecture.fresh.offline', { runner: client }));
    if (freshness.stale) {
      lines.push(freshness.compared ? t('architecture.fresh.stale_last_answer', { count: freshness.changedFiles }) : t('architecture.fresh.stale_last_answer_uncounted'));
    }
  } else if (freshness.stale) {
    tone = 'stale';
    // A runner that no longer holds the files of the graph says that the checkout differs, but not how many files do.
    const now = shortRevision(freshness.revision);
    const moved = !!now && freshness.revision !== graph.revision;
    if (freshness.compared) {
      lines.push(moved
        ? t('architecture.fresh.stale_revision', { count: freshness.changedFiles, revision: now })
        : t('architecture.fresh.stale', { count: freshness.changedFiles }));
    } else {
      lines.push(moved ? t('architecture.fresh.stale_revision_uncounted', { revision: now }) : t('architecture.fresh.stale_uncounted'));
    }
  } else {
    tone = 'fresh';
    lines.push(t('architecture.fresh.current'));
  }
  return { tone, lines, paths: freshness?.stale ? freshness.paths : [] };
}

// ---- where an item sits ----------------------------------------------------------------------------------

/** The identifier that the address uses for an item. The system view is the empty text. */
export const plain = (id: string, rootId: string): string => (id === rootId ? '' : id);

/**
 * The boards above an item, from the system view down to the board that shows the item as a card.
 * The breadcrumbs of the server may end with the item itself, and they may start with the system view.
 */
export function chainOf(itemId: string, breadcrumbs: readonly ArchitectureCrumb[], rootId: string): string[] {
  const ids = breadcrumbs.map((crumb) => plain(crumb.id, rootId));
  if (ids[ids.length - 1] === plain(itemId, rootId)) ids.pop();
  if (ids[0] !== '') ids.unshift('');
  return plain(itemId, rootId) === '' ? [] : ids;
}

/** The board that shows an item as a card. The system view has no such board, so it answers itself. */
export const boardOf = (chain: readonly string[]): string => chain[chain.length - 1] ?? '';

/**
 * The smallest board that holds every item, given the chain of each.
 * It is the deepest board that all chains share.
 */
export function sharedBoard(chains: readonly (readonly string[])[]): string {
  const known = chains.filter((chain) => chain.length > 0);
  if (!known.length) return '';
  let shared = '';
  for (let depth = 0; ; depth++) {
    const id = known[0]![depth];
    if (id === undefined || known.some((chain) => chain[depth] !== id)) return shared;
    shared = id;
  }
}

/** The ids of every card that a board draws: inside the focus, and on both sides of it. */
export function cardsOn(board: ArchitectureBoard): Set<string> {
  return new Set([...board.cards, ...board.usedBy, ...board.uses].map((card) => card.id));
}

/**
 * The card of a board that stands for an item: the item itself, or the nearest board above it that the board draws.
 * Empty when the board shows nothing of the item.
 */
export function cardFor(itemId: string, chain: readonly string[] | undefined, cards: ReadonlySet<string>): string {
  if (cards.has(itemId)) return itemId;
  for (let i = (chain?.length ?? 0) - 1; i >= 0; i--) {
    if (chain![i] && cards.has(chain![i]!)) return chain![i]!;
  }
  return '';
}

/**
 * Where to go when an item is no longer in the graph: the boards above it, nearest first, and the system view last.
 * `chain` is what the page learned about the item from an earlier graph.
 */
export function fallbacks(chain: readonly string[] | undefined): string[] {
  const above = [...(chain ?? [])].reverse().filter((id) => id !== '');
  return [...above, ''];
}

/**
 * The items that an identifier names above itself when it carries a path, nearest first.
 * A definition names its file, and a file or a folder names each folder above it.
 * An identifier of another kind, such as an area or a store, carries no path and names nothing.
 * The page uses this after a reload, when it has learned nothing yet about an item that the graph lost.
 */
export function pathAncestors(id: string): string[] {
  const kind = id.slice(0, 2);
  if (kind !== 's:' && kind !== 'f:' && kind !== 'd:') return [];
  let path = id.slice(2);
  const above: string[] = [];
  if (kind === 's:') {
    const cut = path.lastIndexOf('#');
    if (cut <= 0) return [];
    path = path.slice(0, cut);
    above.push('f:' + path);
  }
  for (let cut = path.lastIndexOf('/'); cut > 0 && above.length < 12; cut = path.lastIndexOf('/')) {
    path = path.slice(0, cut);
    above.push('d:' + path);
  }
  return above;
}

/** The path that an identifier carries: the file of a definition, or the path of a file or a folder. Empty for another kind. */
export function pathIn(id: string): string {
  const kind = id.slice(0, 2);
  if (kind === 's:') return id.slice(2, Math.max(2, id.lastIndexOf('#')));
  return kind === 'f:' || kind === 'd:' ? id.slice(2) : '';
}

/**
 * The first paragraph of an agent's text as plain words, for the two lines that the strip of an answer shows.
 * The marks of the formatting are taken out. The panel of the whole answer shows the formatted text.
 */
export function firstWords(text: string): string {
  const first = text.trim().split(/\n\s*\n/)[0] ?? '';
  return first
    .replace(/^\s*#{1,6}\s+/gm, '')
    .replace(/^\s*(?:[-*+]|\d+[.)])\s+/gm, '')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\*\*|`/g, '')
    .replace(/\s+/g, ' ')
    .trim()
    .slice(0, 600);
}

// ---- marks -----------------------------------------------------------------------------------------------

export interface Marked { marks: Map<string, BoardMark>; links: Set<string> | undefined }

/** One numbered thing that a tour, a flow or an answer points at. */
export interface Pointer { itemId: string; note: string; joined: boolean }

/**
 * The marks of a board for a numbered path.
 * A pointer that the board does not draw is marked on the card that holds it. When two pointers share a card,
 * the current one leads, and the earlier one otherwise; the card lists the numbers of the others too, so no step
 * of the path disappears inside a shared parent. `ordered` is false for an answer that is a set and no path.
 */
export function marksFor(
  pointers: readonly Pointer[], current: number, chains: ReadonlyMap<string, readonly string[]>, board: ArchitectureBoard | null | undefined,
  tone: 'step' | 'answer', ordered: boolean,
): Marked {
  const marks = new Map<string, BoardMark>();
  const links = ordered ? new Set<string>() : undefined;
  if (!board) return { marks, links };
  const cards = cardsOn(board);
  const held = new Map<string, number[]>();
  let before = '';
  pointers.forEach((pointer, index) => {
    const card = cardFor(pointer.itemId, chains.get(pointer.itemId), cards);
    if (card) {
      const orders = held.get(card) ?? [];
      if (!orders.includes(index + 1)) orders.push(index + 1);
      held.set(card, orders);
      const now = ordered && index === current;
      const mark = marks.get(card);
      if (!mark || (now && mark.tone !== 'current')) {
        marks.set(card, { tone: now ? 'current' : tone, order: index + 1, ...(pointer.note && { note: pointer.note }) });
      }
      // The arrow of a board points from the user to what it uses. A reply runs against it, so both directions count.
      if (links && before && before !== card && pointer.joined) {
        links.add(linkKey(before, card));
        links.add(linkKey(card, before));
      }
    }
    before = card;
  });
  for (const [card, orders] of held) {
    const mark = marks.get(card)!;
    const also = orders.filter((order) => order !== mark.order);
    if (also.length) marks.set(card, { ...mark, also });
  }
  return { marks, links };
}

export const flowPointers = (flow: ArchitectureFlow): Pointer[] =>
  flow.steps.map((step) => ({ itemId: step.itemId, note: step.note, joined: step.basis !== ArchitectureBasis.UNSPECIFIED }));

export const answerPointers = (answer: ArchitectureAnswer): Pointer[] =>
  answer.items.map((item) => ({ itemId: item.itemId, note: item.note, joined: answer.walkthrough }));

/** The evidence of a finding that lies in the file of an item. An area or a folder has none of its own. */
export const findingEvidenceOf = (finding: ArchitectureFinding, itemId: string): ArchitectureEvidence[] =>
  finding.evidence.filter((e) => itemId === 'f:' + e.path);

/** The items of a finding, each with the notes of its evidence. A finding is a set: its items are marked together. */
export const findingPointers = (finding: ArchitectureFinding): Pointer[] =>
  finding.itemIds.map((itemId) => ({ itemId, note: findingEvidenceOf(finding, itemId).map((e) => e.note).filter(Boolean).join(' '), joined: false }));

/** A request that a person can hand to a coding agent to fix a finding. It names the items, the files and the lines. */
export function fixRequest(finding: ArchitectureFinding, nameOf: (id: string) => string): string {
  const lines = [t('architecture.findings.request_intro'), '', finding.title, finding.detail];
  if (finding.itemIds.length) lines.push('', t('architecture.findings.request_items'), ...finding.itemIds.map((id) => '- ' + nameOf(id) + (id.startsWith('f:') ? ` (${id.slice(2)})` : '')));
  if (finding.evidence.length) lines.push('', t('architecture.findings.request_evidence'),
    ...finding.evidence.map((e) => '- ' + e.path + (e.line ? ':' + e.line : '') + (e.note ? ' ' + e.note : '')));
  return lines.join('\n');
}

// ---- the words of a flow ---------------------------------------------------------------------------------

/** The kind of a connection in a few words, for a sentence of a flow. */
export function linkKindWord(kind: ArchitectureLinkKind): string {
  switch (kind) {
    case ArchitectureLinkKind.IMPORT: return t('architecture.link.import');
    case ArchitectureLinkKind.CALL: return t('architecture.link.call');
    case ArchitectureLinkKind.HTTP: return t('architecture.link.http');
    case ArchitectureLinkKind.RPC: return t('architecture.link.rpc');
    case ArchitectureLinkKind.MESSAGE: return t('architecture.link.message');
    case ArchitectureLinkKind.STORE_READ: return t('architecture.link.store_read');
    case ArchitectureLinkKind.STORE_WRITE: return t('architecture.link.store_write');
    case ArchitectureLinkKind.QUEUE: return t('architecture.link.queue');
    case ArchitectureLinkKind.EXTERNAL: return t('architecture.link.external');
    default: return t('architecture.link.other');
  }
}

/**
 * How a step is reached from the step before it, in words.
 * The first step has no connection. A later step without one is a gap, and the page says so.
 */
export function stepReach(step: ArchitectureFlowStep, index: number): { text: string; tone: 'observed' | 'inferred' | 'gap' | 'first' } {
  if (index === 0) return { text: t('architecture.flow.first_step'), tone: 'first' };
  const kind = linkKindWord(step.linkKind);
  switch (step.basis) {
    case ArchitectureBasis.OBSERVED: return { text: t('architecture.flow.reach_observed', { kind }), tone: 'observed' };
    case ArchitectureBasis.INFERRED: return { text: t('architecture.flow.reach_inferred', { kind }), tone: 'inferred' };
    case ArchitectureBasis.MIXED: return { text: t('architecture.flow.reach_mixed', { kind }), tone: 'inferred' };
    default: return { text: t('architecture.flow.reach_gap'), tone: 'gap' };
  }
}

/** What a step says when it runs in another process than the step before it. Empty when it stays in one process. */
export function crossingText(steps: readonly ArchitectureFlowStep[], index: number): string {
  const step = steps[index];
  if (!step?.crossesProcess || index === 0) return '';
  const from = steps[index - 1]?.process ?? '';
  if (from && step.process) return t('architecture.flow.crosses_from_to', { from, to: step.process });
  if (step.process) return t('architecture.flow.crosses_to', { to: step.process });
  return t('architecture.flow.crosses');
}

/** Who wrote a flow, in words. */
export function originWord(origin: string): string {
  if (origin === 'agent') return t('architecture.flow.origin_agent');
  if (origin === 'traced') return t('architecture.flow.origin_traced');
  if (origin === 'person') return t('architecture.flow.origin_person');
  return '';
}

/** Keeps a step number inside its flow. */
export const stepIn = (step: number, length: number): number => Math.max(0, Math.min(Math.max(0, length - 1), step));

/**
 * The walkthrough that the board of a screen plays. A static screen, which draws components and makes no request, has
 * none, and plays the screen alone, so that its board still holds everything behind it, as Floorplan's board of a
 * screen opens without a walkthrough. Its identifier is the one that the server gives the walkthrough of a screen.
 */
export function screenFlow(screen: ArchitectureScreen): ArchitectureFlow {
  if (screen.walkthrough) return screen.walkthrough;
  const label = screen.label || screen.route || screen.path;
  return create(ArchitectureFlowSchema, {
    id: 'screen:' + screen.itemId, origin: 'screen', title: t('architecture.screens.static_title', { label }),
    description: t('architecture.screens.static_description', { label }), steps: [{ itemId: screen.itemId, label }],
  });
}

/**
 * The screens that an item shows up behind, as Floorplan's "Shown on these screens": every screen whose walkthrough or
 * items behind it hold the item, or a definition of the file. The screen's own file is not behind itself.
 */
export function screensOf(screens: readonly ArchitectureScreen[], itemId: string, rootId: string): ArchitectureScreen[] {
  const id = plain(itemId, rootId);
  if (!id) return [];
  const definitions = id.startsWith('f:') ? 's:' + id.slice(2) + '#' : '';
  const holds = (one: string) => { const other = plain(one, rootId); return other === id || (!!definitions && other.startsWith(definitions)); };
  return screens.filter((screen) => plain(screen.itemId, rootId) !== id
    && (screen.behind.some(holds) || !!screen.walkthrough?.steps.some((one) => holds(one.itemId))));
}
