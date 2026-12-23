// A saved Architecture graph read from a fixture file, so that the website can be drawn against a
// graph that the real server built.
//
// The test server computes the boards of its own sample. A fixture is different: it holds boards
// that another program already computed, and the test server only looks them up. The file is one
// JSON document in this shape. Every message is in the JSON form of its generated message in
// src/contracts/proto/lgtm/v1/architecture.proto: field names in lower camel case, enumerations by
// name, and times as text.
//
//   {
//     "schema": 1,
//     "graph":  { ... one ArchitectureGraph: info, tour, flows, entryPoints, screens, findings,
//                 recentChanges, corrections, processes ... },
//     "boards": { "<item id>": { ... one ArchitectureBoard ... },
//                 "<item id>": [ { ... page 0 ... }, { ... page 1 ... } ] },
//     "items":  { "<item id>": { ... one ArchitectureItem ... } },
//     "connections": { "<from item id>": { "<to item id>": { ... one GetArchitectureConnectionResponse ... } } }
//   }
//
// The board of the system view is stored under the identifier in `graph.info.rootId`. A board with
// several pages is a list in the order of its pages. An item or a connection that the file leaves
// out is answered from the cards of the boards, with nothing else in it.
//
// The filters of a board are applied to the stored board. A hidden status removes its cards, and a
// hidden kind removes its part from every link. A search reads the cards of every board and item.
// A traced path follows the single connections of the file. A correction is kept and listed, and a
// rename, a description and a status are applied to the cards. A move and a stated or hidden link
// are not drawn, because the file holds finished boards. An edit of a step of a flow or of a stop of
// the tour is kept and listed, and not drawn either.
//
// The environment variable LGTM_MOCK_ARCHITECTURE_FIXTURE names the file. See serve.ts.
import { fromJson, type JsonValue } from '@bufbuild/protobuf';
import {
  ArchitectureBasis as Basis, ArchitectureItemKind as Kind, ArchitectureBoardSchema, ArchitectureCorrectionKind as CorrectionKind, ArchitectureExportFormat as ExportFormat,
  ArchitectureGraphSchema, ArchitectureItemSchema, GetArchitectureConnectionResponseSchema, ArchitectureLinkKind as LinkKind,
} from '@lgtm/api/architecture';
import type { Board, Card, ConnectionPage, Correction, Flow, FlowStep, GraphReader, GraphSummary, Hit, Item, Link } from './architecture-graph.ts';
import { componentPlacements, CONNECTION_PAGE, MAX_FOCUSED_CARDS, MAX_HITS } from './architecture-graph.ts';
import type { PageInput, PageLink, PageNode } from './architecture-page-data.ts';

/** The parsed JSON document of a fixture file. */
export interface GraphFixture {
  schema?: number;
  graph: JsonValue;
  boards?: Record<string, JsonValue>;
  items?: Record<string, JsonValue>;
  connections?: Record<string, Record<string, JsonValue>>;
}

const loose = { ignoreUnknownFields: true };

/** Reads a fixture as one saved graph of a repository, with the corrections of the person. */
export function fixtureGraph(fixture: GraphFixture, repositoryId: string, corrections: Correction[] = [], renew: { id?: string; revision?: string } = {}): GraphReader {
  const graph = fromJson(ArchitectureGraphSchema, fixture.graph, loose) as unknown as GraphSummary;
  if (!graph.info?.id) throw new Error('The fixture has no graph.info.id.');
  graph.info.repositoryId = repositoryId;
  // A later job of the test server saves the same boards again under a new identifier and commit.
  if (renew.id) graph.info.id = renew.id;
  if (renew.revision) graph.info.revision = renew.revision;
  const root = graph.info.rootId || 'sys';
  const boards = new Map<string, Board[]>();
  for (const [id, value] of Object.entries(fixture.boards ?? {})) {
    boards.set(id, (Array.isArray(value) ? value : [value]).map((page) => fromJson(ArchitectureBoardSchema, page, loose) as unknown as Board));
  }
  const items = new Map<string, Item>();
  for (const [id, value] of Object.entries(fixture.items ?? {})) items.set(id, fromJson(ArchitectureItemSchema, value, loose) as unknown as Item);
  const connections = new Map<string, ConnectionPage>();
  for (const [from, row] of Object.entries(fixture.connections ?? {})) for (const [to, value] of Object.entries(row)) {
    connections.set(from + '\n' + to, fromJson(GetArchitectureConnectionResponseSchema, value, loose) as unknown as ConnectionPage);
  }

  // Every card that the file names, and the board that shows it.
  const cards = new Map<string, Card>(), shownOn = new Map<string, Board>();
  for (const pages of boards.values()) for (const board of pages) {
    if (board.focus && !cards.has(board.focus.id)) cards.set(board.focus.id, board.focus);
    for (const card of board.cards) { cards.set(card.id, card); if (!shownOn.has(card.id)) shownOn.set(card.id, board); }
    for (const card of [...board.usedBy, ...board.uses]) if (!cards.has(card.id)) cards.set(card.id, card);
  }
  for (const item of items.values()) if (item.card) cards.set(item.card.id, item.card);

  const listed: Correction[] = corrections.map((correction) => ({ ...correction, applied: cards.has(correction.itemId) && (!correction.toItemId || cards.has(correction.toItemId)) }));
  const patch = (card: Card): Card => {
    const next = { ...card };
    for (const correction of listed) {
      if (!correction.applied || correction.itemId !== card.id) continue;
      if (correction.kind === CorrectionKind.RENAME) { next.label = correction.text; next.corrected = true; }
      if (correction.kind === CorrectionKind.DESCRIBE) { next.summary = correction.text; next.corrected = true; }
      if (correction.kind === CorrectionKind.STATUS) { next.status = correction.status; next.corrected = true; }
    }
    return next;
  };
  const summary: GraphSummary = { ...graph, corrections: listed, info: { ...graph.info, corrections: listed.filter((c) => c.applied).length } };
  const text = (card: Card) => `${card.label} ${card.path} ${card.address} ${card.method} ${card.summary}`.toLowerCase();

  return {
    info: () => summary.info,
    summary: () => summary,
    has: (itemId) => cards.has(itemId),
    files: () => Number((summary.info.counts as { files?: number } | undefined)?.files ?? 0),
    // A fixture file holds boards and not the requests of its scan, so it joins no other repository.
    systemFacts: () => ({ requests: [], endpoints: [], calls: [], handlers: [] }),
    board(itemId, page, hiddenKinds, hiddenStatuses) {
      const id = itemId || root;
      const pages = boards.get(id) ?? (id === root ? boards.get('') : undefined);
      if (!pages?.length) {
        const card = cards.get(id);
        if (!card) return undefined;
        // An item without a stored board, such as a symbol, has an empty board of its own.
        return { graphId: summary.info.id, focus: patch(card), breadcrumbs: items.get(id)?.breadcrumbs ?? [], cards: [], usedBy: [], uses: [], links: [], moreCards: 0, moreUsedBy: 0, moreUses: 0, page: 0, pages: 1 };
      }
      const board = pages[Math.min(Math.max(0, page), pages.length - 1)]!;
      const keep = (list: Card[]) => list.filter((card) => !hiddenStatuses.includes(card.status)).map(patch);
      const shown = { cards: keep(board.cards), usedBy: keep(board.usedBy), uses: keep(board.uses) };
      const drawn = new Set([...shown.cards, ...shown.usedBy, ...shown.uses].map((card) => card.id));
      const links: Link[] = [];
      for (const link of board.links) {
        if (!drawn.has(link.from) || !drawn.has(link.to)) continue;
        const parts = link.parts.filter((part) => !hiddenKinds.includes(part.kind));
        if (!parts.length && link.parts.length) continue;
        const observed = parts.some((part) => part.observed > 0), inferred = parts.some((part) => part.inferred > 0);
        links.push(parts.length === link.parts.length ? link : {
          ...link, parts, connections: parts.reduce((sum, part) => sum + part.observed + part.inferred, 0),
          basis: observed && inferred ? Basis.MIXED : inferred ? Basis.INFERRED : Basis.OBSERVED,
        });
      }
      return { ...board, ...shown, links, graphId: summary.info.id, focus: patch(board.focus), page: Math.min(Math.max(0, page), pages.length - 1), pages: Math.max(board.pages, pages.length) };
    },
    // A stored graph holds boards and no single connections, so a focused board keeps the stored arrows between its cards.
    focusedBoard(itemIds, hiddenKinds, hiddenStatuses) {
      const given = [...new Set(itemIds)].filter((id) => id !== root && cards.has(id)).slice(0, MAX_FOCUSED_CARDS);
      if (!given.length) return undefined;
      const set = new Set(given);
      const links = new Map<string, Link>();
      for (const pages of boards.values()) for (const board of pages) for (const link of board.links) {
        if (set.has(link.from) && set.has(link.to) && link.parts.some((part) => !hiddenKinds.includes(part.kind))) links.set(link.from + '\n' + link.to, link);
      }
      const top = boards.get(root)?.[0]?.focus ?? boards.get('')?.[0]?.focus ?? cards.get(root);
      if (!top) return undefined;
      return {
        graphId: summary.info.id, focus: patch(top), breadcrumbs: [], cards: given.map((id) => patch(cards.get(id)!)).filter((card) => !hiddenStatuses.includes(card.status)),
        usedBy: [], uses: [], links: [...links.values()], moreCards: 0, moreUsedBy: 0, moreUses: 0, page: 0, pages: 1,
      };
    },
    item(itemId) {
      const stored = items.get(itemId);
      const card = stored?.card ?? cards.get(itemId);
      if (!card) return undefined;
      const mine = listed.filter((correction) => correction.itemId === itemId || correction.toItemId === itemId);
      const base: Item = stored ?? {
        card, details: '', breadcrumbs: shownOn.get(itemId)?.breadcrumbs ?? [], evidence: [], usedBy: [], uses: [], usedByTotal: 0, usesTotal: 0, endpoints: [], symbols: [],
        findings: [], corrections: [], notes: [], openPath: card.path, openLine: card.line, flowIds: [], describedBy: 'scan', descriptionOutdated: false,
      };
      return {
        ...base, card: patch(card), corrections: mine,
        notes: [...base.notes, ...mine.filter((c) => c.kind === CorrectionKind.NOTE && c.itemId === itemId).map((c) => c.text)],
      };
    },
    connection(from, to, page) {
      const stored = connections.get(from + '\n' + to);
      const a = cards.get(from), b = cards.get(to);
      if (!stored) return a && b ? { connections: [], total: 0, from: patch(a), to: patch(b) } : undefined;
      const at = Math.max(0, page);
      return { ...stored, connections: stored.connections.slice(at * CONNECTION_PAGE, (at + 1) * CONNECTION_PAGE), total: Math.max(stored.total, stored.connections.length) };
    },
    components(board, paths) {
      return componentPlacements(board, paths, [...cards.values()].filter((card) => card.kind === Kind.FILE && card.path)
        .map((card) => {
          const parents = shownOn.get(card.id)?.breadcrumbs ?? items.get(card.id)?.breadcrumbs ?? [];
          return { path: card.path, chain: [card, ...parents.slice().reverse().map((crumb) => cards.has(crumb.id) ? patch(cards.get(crumb.id)!) : crumb)] };
        }));
    },
    search(query, kinds) {
      const words = query.toLowerCase().split(/\s+/).filter(Boolean);
      if (!words.length) return { hits: [], total: 0 };
      const found = [...cards.values()].filter((card) => card.id !== root && (!kinds.length || kinds.includes(card.kind)) && words.every((word) => text(card).includes(word)))
        .sort((x, y) => Number(y.label.toLowerCase().includes(words[0]!)) - Number(x.label.toLowerCase().includes(words[0]!)) || x.label.localeCompare(y.label));
      const hit = (card: Card): Hit => {
        const board = shownOn.get(card.id);
        return { card: patch(card), boardId: board?.focus.id ?? root, breadcrumbs: board?.breadcrumbs ?? [] };
      };
      return { hits: found.slice(0, MAX_HITS).map(hit), total: found.length };
    },
    path(from, to) {
      const next = new Map<string, { to: string; step: Omit<FlowStep, 'note' | 'label' | 'process' | 'itemId'> }[]>();
      for (const stored of connections.values()) for (const single of stored.connections) {
        next.set(single.from.id, [...(next.get(single.from.id) ?? []), { to: single.to.id, step: { basis: single.basis, linkKind: single.kind, crossesProcess: single.crossesProcess, evidence: single.evidence } }]);
        cards.set(single.from.id, cards.get(single.from.id) ?? single.from);
        cards.set(single.to.id, cards.get(single.to.id) ?? single.to);
      }
      const came = new Map<string, { from: string; step?: Omit<FlowStep, 'note' | 'label' | 'process' | 'itemId'> }>([[from, { from: '' }]]);
      const queue = [from];
      for (let head = 0; head < queue.length && !came.has(to); head++) {
        for (const edge of next.get(queue[head]!) ?? []) if (!came.has(edge.to)) { came.set(edge.to, { from: queue[head]!, step: edge.step }); queue.push(edge.to); }
      }
      if (from === to || !came.has(to)) return undefined;
      const steps: FlowStep[] = [];
      for (let at = to; at; at = came.get(at)!.from) {
        const card = cards.get(at), reached = came.get(at)!.step;
        steps.unshift({
          itemId: at, note: card?.summary ?? '', label: card?.label ?? at, process: card?.process ?? '', basis: reached?.basis ?? Basis.UNSPECIFIED,
          linkKind: reached?.linkKind ?? LinkKind.UNSPECIFIED, crossesProcess: reached?.crossesProcess ?? false, evidence: reached?.evidence ?? [],
        });
      }
      const flow: Flow = { id: `trace:${from}:${to}`, title: `${steps[0]!.label} to ${steps.at(-1)!.label}`, description: 'The shortest path of connections that the fixture holds.', steps, origin: 'traced' };
      return flow;
    },
    // A stored graph holds boards, so the page holds the cards of the boards under their focus, and the arrows
    // between the cards of one board. Arrows between siblings never repeat on a board above them.
    pageInput() {
      const top = boards.get(root)?.[0]?.focus ?? boards.get('')?.[0]?.focus ?? cards.get(root);
      const out: PageNode[] = [], links: PageLink[] = [], placed = new Set<string>();
      const node = (card: Card, parent: string): PageNode => {
        const c = patch(card);
        const notes = [...(items.get(c.id)?.notes ?? []), ...listed.filter((x) => x.applied && x.kind === CorrectionKind.NOTE && x.itemId === c.id).map((x) => x.text)];
        return { id: c.id, kind: c.kind, parent, label: c.label, summary: c.summary, path: c.path, line: c.line, method: c.method, address: c.address, status: c.status, process: c.process, files: c.files, notes, technical: c.technical, detailKind: c.detailKind, changeNote: c.changeNote, changeTaskId: c.changeTaskId };
      };
      const linksOf = (board: Board, keep: Set<string>) => {
        for (const link of board.links) {
          if (!keep.has(link.from) || !keep.has(link.to)) continue;
          for (const part of link.parts) links.push({ from: link.from, to: link.to, kind: part.kind, count: part.observed + part.inferred || 1, crosses: link.crossesProcess, inferred: part.observed === 0 });
        }
      };
      const walk = (id: string) => {
        for (const board of boards.get(id) ?? (id === root ? boards.get('') : undefined) ?? []) {
          const kids = board.cards.filter((card) => !placed.has(card.id));
          for (const card of kids) { placed.add(card.id); out.push(node(card, id)); }
          if (id === root) for (const card of [...board.usedBy, ...board.uses]) if (!placed.has(card.id)) { placed.add(card.id); out.push(node(card, id)); }
          linksOf(board, new Set(id === root ? [...board.cards, ...board.usedBy, ...board.uses].map((card) => card.id) : board.cards.map((card) => card.id)));
          for (const card of kids) walk(card.id);
        }
      };
      if (top) { placed.add(root); out.push({ ...node(top, ''), id: root }); walk(root); }
      const info = summary.info as GraphSummary['info'] & { createdAt?: { seconds?: bigint } };
      const graph = summary as GraphSummary & { tour?: PageInput['tour']; screens?: PageInput['screens']; findings?: PageInput['findings'] };
      return {
        title: String(info.title ?? ''), summary: String(info.summary ?? ''), revision: info.revision,
        createdAt: info.createdAt?.seconds ? Number(info.createdAt.seconds) * 1000 : undefined, nodes: out, links,
        tour: graph.tour ?? [], flows: summary.flows, screens: graph.screens ?? [], changes: summary.recentChanges, work: summary.recentWork ?? [],
        findings: (graph.findings ?? []).filter((finding) => !finding.dismissed),
      };
    },
    export(format, contents) {
      const encode = (value: string) => new TextEncoder().encode(value);
      const name = summary.info.title.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'architecture';
      if (format === ExportFormat.MARKDOWN) {
        const lines = [`# ${summary.info.title}`, '', String(summary.info.summary ?? ''), '', '## Flows', ''];
        for (const flow of summary.flows) lines.push(`### ${flow.title}`, '', flow.description, '', ...flow.steps.map((step, at) => `${at + 1}. ${step.label}: ${step.note}`), '');
        return { fileName: `${name}-architecture.md`, mediaType: 'text/markdown; charset=utf-8', data: encode(lines.join('\n') + '\n') };
      }
      // Without the recent work, the file names no task: the fields of a task stay out wherever the fixture holds them.
      const task = new Set(['recentWork', 'taskId', 'changeNote', 'changeTaskId']);
      const keep = contents?.recentWork ? undefined : (key: string, value: unknown) => (task.has(key) ? undefined : value);
      return { fileName: `${name}-architecture.json`, mediaType: 'application/json', data: encode(JSON.stringify({ schemaVersion: 1, ...fixture }, keep, 1)) };
    },
  };
}
