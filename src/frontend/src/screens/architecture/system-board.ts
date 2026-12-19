// The boards of several repositories viewed together, composed from the saved system view of each one.
//
// The combined view draws on the canvas of the Architecture board, so that it pans, zooms, drills in and reads links as
// the board of one repository does. This file turns the combined view of the server into the boards that the canvas
// draws. It is pure, and the same view always gives the same boards.
//
// The overview holds one card for each deployable part of each repository, such as a website, an interface for
// programs or a worker, named with its repository. A repository whose system view holds no deployable part, or that
// has no saved graph, is one card. An arrow joins two parts wherever a call of one repository meets what another
// answers, and the server names the part at each end (`fromPart` and `toPart`). The arrows between the parts of one
// repository are those of its own system view. Opening the card of a whole repository shows its group: its own system view inside its frame, the cards of the
// other repositories that call into it on the left, and those that it calls on the right. Every arrow between two
// repositories is inferred, because no scan observed it, and nothing of one repository is written into another.
//
// A search of the combined view asks each chosen repository's newest saved graph, and `mergeHits` joins the answers
// into one list in which every hit names its repository.
import { create } from '@bufbuild/protobuf';
import {
  ArchitectureAreaKind as AreaKind, ArchitectureBasis as Basis, ArchitectureBoardSchema, ArchitectureCardSchema, ArchitectureConnectionSchema, ArchitectureCrumbSchema,
  ArchitectureHitSchema, ArchitectureItemKind as Kind, ArchitectureLinkKind as LinkKind, ArchitectureLinkPartSchema, ArchitectureLinkSchema,
  GetArchitectureConnectionResponseSchema, type ArchitectureBoard, type ArchitectureCard, type ArchitectureHit, type ArchitectureLink, type ArchitectureSystem, type ArchitectureSystemLink,
  type GetArchitectureConnectionResponse,
} from '@lgtm/api/architecture';
import { t } from '../../texts';
import { cardTitle } from './board/words';

/**
 * True for a card of a system view that is a deployable part: an area of the kind interface, service or worker, or an
 * area of no kind whose files run in one process. The server finds the part at each end of a link by the same rule.
 */
export function isDeployable(card: ArchitectureCard): boolean {
  if (card.kind !== Kind.AREA) return false;
  return DEPLOYABLE.has(card.areaKind) || (card.areaKind === AreaKind.UNSPECIFIED && !!card.process);
}
const DEPLOYABLE = new Set([AreaKind.INTERFACE, AreaKind.SERVICE, AreaKind.WORKER]);

/** The identifier of the overview, the board of every chosen repository. */
export const OVERVIEW = 'system';

/** What a card of a combined board stands for: a whole repository, or one card of the system view of a repository. */
export interface SystemEnd {
  repositoryId: string;
  /** The card of the repository's system view. Null for the card of a whole repository. */
  card: ArchitectureCard | null;
}

export interface SystemBoard {
  board: ArchitectureBoard;
  /** What each card of the board stands for, by the identifier of the card on the board. */
  ends: Map<string, SystemEnd>;
  /** The links of the server behind each arrow of the board, by the identifiers of its two cards on the board. */
  behind: Map<string, ArchitectureSystemLink[]>;
}

/** The identifier of the card of a whole repository on the overview. */
export const repositoryCard = (repositoryId: string): string => 'repository ' + repositoryId;
/** The identifier of a card of a repository's system view on a group board. Card identifiers of two repositories may be alike. */
export const partCard = (repositoryId: string, cardId: string): string => repositoryId + ' ' + cardId;
const arrowKey = (from: string, to: string): string => from + '\u0000' + to;

/** The name of the view: the names of the repositories, joined. */
export const systemTitle = (system: ArchitectureSystem): string => system.parts.map((part) => part.name).join(' + ');

/** Adds one link of the server to the arrow between two cards, and gathers the kinds of connection on that arrow. */
function gather(arrows: Map<string, ArchitectureLink>, behind: Map<string, ArchitectureSystemLink[]>, from: string, to: string, link: ArchitectureSystemLink): void {
  const key = arrowKey(from, to);
  const kind = link.kind || LinkKind.HTTP;
  let arrow = arrows.get(key);
  if (!arrow) {
    arrow = create(ArchitectureLinkSchema, { from, to, basis: Basis.INFERRED, label: link.label, crossesProcess: true });
    arrows.set(key, arrow);
    behind.set(key, []);
  }
  arrow.connections += link.connections;
  const part = arrow.parts.find((one) => one.kind === kind);
  if (part) part.inferred += link.connections;
  else arrow.parts.push(create(ArchitectureLinkPartSchema, { kind, inferred: link.connections }));
  // An arrow that gathers several calls of different labels names none of them.
  if (arrow.label !== link.label) arrow.label = '';
  behind.get(key)!.push(link);
}

/**
 * The board that a combined view draws. `group` names the repository whose group is open, or is empty for the overview.
 * A group of a repository without a saved graph cannot be opened, and the overview is drawn instead.
 */
export function systemBoard(system: ArchitectureSystem, group: string): SystemBoard {
  const ends = new Map<string, SystemEnd>();
  const arrows = new Map<string, ArchitectureLink>();
  const behind = new Map<string, ArchitectureSystemLink[]>();
  const title = systemTitle(system);
  const overview = create(ArchitectureCardSchema, { id: OVERVIEW, kind: Kind.SYSTEM, label: title });
  const crumbs = [create(ArchitectureCrumbSchema, { id: OVERVIEW, label: title, kind: Kind.SYSTEM })];
  const part = system.parts.find((one) => one.repositoryId === group && !one.missing && one.board);

  if (!part) {
    const cards: ArchitectureCard[] = [];
    // The card that stands for an end of a link in each repository: its deployable part, or else the whole repository.
    const endOf = new Map<string, (partId: string) => string>();
    for (const one of system.parts) {
      const inside = one.board?.cards ?? [];
      const deployables = one.missing ? [] : inside.filter(isDeployable);
      // The card of the whole repository. A repository with deployable parts gets it only when an end names no part.
      const whole = (rest: readonly ArchitectureCard[]): string => {
        const id = repositoryCard(one.repositoryId);
        if (ends.has(id)) return id;
        ends.set(id, { repositoryId: one.repositoryId, card: null });
        cards.push(create(ArchitectureCardSchema, {
          id, kind: Kind.SYSTEM, label: one.name,
          summary: one.missing ? t('architecture.system.missing') : rest.map(cardTitle).join(', '),
          children: one.missing ? 0 : rest.length,
          files: rest.reduce((sum, card) => sum + card.files, 0),
          lines: rest.reduce((sum, card) => sum + card.lines, 0),
        }));
        return id;
      };
      if (!deployables.length) {
        whole(inside);
        endOf.set(one.repositoryId, () => repositoryCard(one.repositoryId));
        continue;
      }
      const own = new Set(deployables.map((card) => card.id));
      for (const card of deployables) {
        const id = partCard(one.repositoryId, card.id);
        ends.set(id, { repositoryId: one.repositoryId, card });
        // Every part names its repository, because two repositories may hold parts of the same name.
        cards.push({ ...card, id, label: `${cardTitle(card)} · ${one.name}` });
      }
      endOf.set(one.repositoryId, (partId) => (own.has(partId) ? partCard(one.repositoryId, partId) : whole(inside.filter((card) => !own.has(card.id)))));
      // The arrows between the parts of one repository are those of its own system view.
      for (const link of one.board!.links) {
        if (own.has(link.from) && own.has(link.to)) {
          const from = partCard(one.repositoryId, link.from), to = partCard(one.repositoryId, link.to);
          arrows.set(arrowKey(from, to), { ...link, from, to });
        }
      }
    }
    for (const link of system.links) {
      const from = endOf.get(link.fromRepositoryId)?.(link.fromPart), to = endOf.get(link.toRepositoryId)?.(link.toPart);
      if (from && to) gather(arrows, behind, from, to, link);
    }
    const board = create(ArchitectureBoardSchema, { graphId: OVERVIEW + ' ' + system.parts.map((one) => one.repositoryId).join(' '), focus: overview, breadcrumbs: crumbs, cards, links: [...arrows.values()], pages: 1 });
    return { board, ends, behind };
  }

  const own = part.board!;
  const mine = (card: ArchitectureCard): ArchitectureCard => {
    const id = partCard(part.repositoryId, card.id);
    ends.set(id, { repositoryId: part.repositoryId, card });
    return { ...card, id };
  };
  const cards = own.cards.map(mine), usedBy = own.usedBy.map(mine), uses = own.uses.map(mine);
  const focus = create(ArchitectureCardSchema, { id: repositoryCard(part.repositoryId), kind: Kind.SYSTEM, label: part.name, children: cards.length });
  ends.set(focus.id, { repositoryId: part.repositoryId, card: null });
  // An arrow of the repository's own board may end at its system itself, which is the frame of the group here.
  const here = (id: string) => (id === own.focus?.id ? focus.id : partCard(part.repositoryId, id));
  for (const link of own.links) {
    const from = here(link.from), to = here(link.to);
    if (ends.has(from) && ends.has(to)) arrows.set(arrowKey(from, to), { ...link, from, to });
  }
  // A card of another repository, named with its repository, because two repositories may hold cards of the same name.
  const foreign = (repositoryId: string, cardId: string, side: ArchitectureCard[]): string | null => {
    const id = partCard(repositoryId, cardId);
    if (ends.has(id)) return id;
    const other = system.parts.find((one) => one.repositoryId === repositoryId);
    const card = other?.board?.cards.find((one) => one.id === cardId);
    if (!other || !card) return null;
    ends.set(id, { repositoryId, card });
    side.push({ ...card, id, label: `${cardTitle(card)} · ${other.name}`, process: '' });
    return id;
  };
  for (const link of system.links) {
    if (link.fromRepositoryId === part.repositoryId) {
      const to = foreign(link.toRepositoryId, link.to, uses);
      if (to) gather(arrows, behind, partCard(part.repositoryId, link.from), to, link);
    } else if (link.toRepositoryId === part.repositoryId) {
      const from = foreign(link.fromRepositoryId, link.from, usedBy);
      if (from) gather(arrows, behind, from, partCard(part.repositoryId, link.to), link);
    }
  }
  const board = create(ArchitectureBoardSchema, {
    graphId: OVERVIEW + ' ' + system.parts.map((one) => one.repositoryId).join(' '), focus,
    breadcrumbs: [...crumbs, create(ArchitectureCrumbSchema, { id: focus.id, label: part.name, kind: Kind.SYSTEM })],
    cards, usedBy, uses, links: [...arrows.values()], pages: 1,
  });
  return { board, ends, behind };
}

/** The reason that the panel of an arrow gives for one link between two repositories. */
function reason(link: ArchitectureSystemLink): string {
  const call = link.calls[0];
  if ((link.kind || LinkKind.HTTP) === LinkKind.RPC) return t('architecture.system.reason.rpc', { procedure: call?.procedure || link.label });
  return t('architecture.system.reason.http', { match: call?.match || 'exact' });
}

/**
 * The connections behind one arrow of a combined board, in the shape that the panel of a link reads. Each call of the
 * calling repository is one connection. Its evidence is the place of the call, which the scan of the calling repository
 * observed. The connection itself stays inferred.
 */
export function systemConnection(composed: SystemBoard, system: ArchitectureSystem, from: string, to: string): GetArchitectureConnectionResponse | null {
  const links = composed.behind.get(arrowKey(from, to));
  const cards = new Map([...composed.board.cards, ...composed.board.usedBy, ...composed.board.uses].map((card) => [card.id, card]));
  const fromCard = cards.get(from), toCard = cards.get(to);
  if (!links || !fromCard || !toCard) return null;
  const end = (repositoryId: string, cardId: string): ArchitectureCard => {
    const part = system.parts.find((one) => one.repositoryId === repositoryId);
    const card = part?.board?.cards.find((one) => one.id === cardId);
    const id = partCard(repositoryId, cardId);
    return create(ArchitectureCardSchema, card ? { ...card, id, label: `${cardTitle(card)} · ${part!.name}` } : { id, label: cardId });
  };
  const connections = links.flatMap((link) => link.calls.map((call) => create(ArchitectureConnectionSchema, {
    from: end(link.fromRepositoryId, link.from), to: end(link.toRepositoryId, link.to),
    kind: link.kind || LinkKind.HTTP, basis: Basis.INFERRED, label: call.procedure || [call.method, call.address].filter(Boolean).join(' '),
    evidence: [{ path: call.path, line: call.line, note: call.address }], reason: reason(link), crossesProcess: true,
  })));
  const total = links.reduce((sum, link) => sum + link.connections, 0);
  return create(GetArchitectureConnectionResponseSchema, { from: fromCard, to: toCard, connections, total: Math.max(total, connections.length) });
}

/** The hits of one chosen repository, in the order of its own search. */
export interface RepositoryHits { repositoryId: string; name: string; hits: readonly ArchitectureHit[]; total: number }

/** A hit of the combined search, and the repository and the hit of its own search that it stands for. */
export interface CombinedHit { repositoryId: string; hit: ArchitectureHit }

export interface CombinedHits {
  /** The hits as the search box shows them. Each card is named for the combined view, and its first crumb is its repository. */
  hits: ArchitectureHit[];
  /** How many items matched in all the chosen repositories. */
  total: number;
  /** What each shown hit stands for, by the identifier of its card. */
  picks: Map<string, CombinedHit>;
}

/** The most hits that the combined search shows, as one search of one repository does. */
export const MAX_COMBINED_HITS = 40;

/**
 * How well a card matches the words of a query: a label equal to a word first, then a label that starts with it, then a
 * label that holds it, then a path or an address that holds it. Every repository answers by its own rule, so the
 * combined search ranks all hits again by this one rule.
 */
export function hitScore(card: ArchitectureCard, query: string): number {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const label = cardTitle(card).toLowerCase(), where = `${card.path} ${card.method} ${card.address}`.toLowerCase();
  let score = 0;
  for (const word of words) {
    score += label === word ? 8 : label.startsWith(word) ? 6 : label.includes(word) ? 4 : where.includes(word) ? 2 : 1;
  }
  return score;
}

/**
 * Joins the hits of the chosen repositories into one list. The list is ranked by `hitScore`, then by the order of the
 * repositories, then by the order of each repository's own search, and it holds at most MAX_COMBINED_HITS hits.
 */
export function mergeHits(results: readonly RepositoryHits[], query: string): CombinedHits {
  const all = results.flatMap((result, at) => result.hits.flatMap((hit, order) => (hit.card ? [{ result, at, order, hit, card: hit.card, score: hitScore(hit.card, query) }] : [])));
  all.sort((a, b) => b.score - a.score || a.at - b.at || a.order - b.order);
  const picks = new Map<string, CombinedHit>();
  const hits = all.slice(0, MAX_COMBINED_HITS).map(({ result, hit, card }) => {
    const id = partCard(result.repositoryId, card.id);
    picks.set(id, { repositoryId: result.repositoryId, hit });
    // The first crumb of a hit is the system of its own graph. The combined search names the repository there instead.
    const crumbs = hit.breadcrumbs.slice(hit.breadcrumbs[0]?.kind === Kind.SYSTEM ? 1 : 0);
    return create(ArchitectureHitSchema, {
      card: { ...card, id }, boardId: hit.boardId,
      breadcrumbs: [create(ArchitectureCrumbSchema, { id: repositoryCard(result.repositoryId), label: result.name, kind: Kind.SYSTEM }), ...crumbs],
    });
  });
  return { hits, total: results.reduce((sum, result) => sum + Math.max(result.total, result.hits.length), 0), picks };
}
