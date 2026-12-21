// The map beside the product cards: the repository's architecture graph, with the parts of the chosen products drawn bold
// and everything else quiet. It reads the saved graph of the repository and starts nothing. Without a server, a graph or a
// reply, it draws nothing, and the step shows the cards alone. In sample mode the map draws a small sample board.
//
// The real graph builds its areas without paths, and only its files and folders carry one. A path of a product is therefore
// found by a search of the graph, and every area above a hit is marked. The sample board and any area with a path of
// its own are matched by the path directly.
import { create } from '@bufbuild/protobuf';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { ArchitectureAreaKind, ArchitectureBoardSchema, ArchitectureCardSchema, ArchitectureItemKind as Kind, type ArchitectureBoard } from '@lgtm/api/architecture';
import { BoardView, type BoardMark } from '../architecture/board';
import { graphReader, watchArchitecture, type BoardQuery, type GraphReader } from '../../server/architecture';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import { cardHoldsPath } from './products-paths';

const query = (itemId: string, page: number): BoardQuery => ({ itemId, page, hiddenKinds: [], hiddenStatuses: [] });

/** Where a path of a product sits on the map: the ids of every item that holds it, and the nearest area that names it. */
export interface Placed { ids: string[]; role: string }

/** What the step needs of the map: the reader, or a sample board, and where each path of a product sits. */
export interface ProductsGraph {
  /** Reads one board. Null while the repository has no saved graph. */
  read: ((place: { itemId: string; page: number }, signal: AbortSignal) => Promise<ArchitectureBoard>) | null;
  /** Where each path sits, once it was found. */
  placed: ReadonlyMap<string, Placed>;
}

const sampleCard = (path: string) => create(ArchitectureCardSchema, { id: path, kind: Kind.AREA, areaKind: ArchitectureAreaKind.UNSPECIFIED, label: path, path });

/** A board for sample mode: one card for each top folder or file that a product names. */
export function sampleBoard(paths: readonly string[]): ArchitectureBoard {
  const tops = [...new Set(paths.map((path) => path.split('/')[0]!))];
  return create(ArchitectureBoardSchema, { graphId: 'sample', cards: tops.map(sampleCard), pages: 1 });
}

/** The saved graph of a repository, and where `paths` sit on it. */
export function useProductsGraph(repositoryId: string, paths: readonly string[], sample: boolean): ProductsGraph {
  const [scope] = useState(captureSession);
  const [graphId, setGraphId] = useState('');
  const [placed, setPlaced] = useState<ReadonlyMap<string, Placed>>(new Map());
  const wanted = paths.join('\n');
  useEffect(() => {
    if (sample || !scope) return undefined;
    return watchArchitecture(scope, repositoryId, (state) => setGraphId(state.graph?.id ?? ''), () => setGraphId(''));
  }, [scope, repositoryId, sample]);
  const reader: GraphReader | null = scope && graphId && !sample ? graphReader(scope, graphId) : null;
  useEffect(() => {
    if (sample) {
      setPlaced(new Map(paths.map((path) => [path, { ids: [path.split('/')[0]!], role: '' }])));
      return undefined;
    }
    if (!reader) { setPlaced(new Map()); return undefined; }
    const stop = new AbortController();
    const kinds = [Kind.AREA, Kind.FOLDER, Kind.FILE];
    Promise.all(paths.map(async (path): Promise<[string, Placed]> => {
      const found = await reader.search(path, kinds, stop.signal).catch(() => ({ hits: [], total: 0 }));
      const ids = new Set<string>();
      let role = '';
      for (const hit of found.hits) {
        if (!cardHoldsPath(hit.card?.path ?? '', path)) continue;
        if (hit.card) ids.add(hit.card.id);
        for (const crumb of hit.breadcrumbs) {
          ids.add(crumb.id);
          if (crumb.kind === Kind.AREA && !role) role = crumb.label;
        }
      }
      return [path, { ids: [...ids], role }];
    })).then((all) => { if (!stop.signal.aborted) setPlaced(new Map(all)); });
    return () => stop.abort();
  }, [reader, sample, wanted]);
  const read = useMemo<ProductsGraph['read']>(() => {
    if (sample) return () => Promise.resolve(sampleBoard(paths));
    return reader ? (place, signal) => reader.board(query(place.itemId, place.page), signal) : null;
  }, [reader, sample, wanted]);
  return { read, placed };
}

/** The map. It marks the cards that hold a path of `paths`, and lets the person open a card, go up and turn pages. */
export function ProductsMap({ graph, paths }: { graph: ProductsGraph; paths: readonly string[] }) {
  const [trail, setTrail] = useState<string[]>([]);
  const [page, setPage] = useState(0);
  const [selected, setSelected] = useState<string | null>(null);
  const [board, setBoard] = useState<ArchitectureBoard | null>(null);
  const itemId = trail[trail.length - 1] ?? '';
  const { read } = graph;
  useEffect(() => {
    if (!read) { setBoard(null); return undefined; }
    const stop = new AbortController();
    read({ itemId, page }, stop.signal).then((next) => { if (!stop.signal.aborted) setBoard(next); }, () => { if (!stop.signal.aborted) setBoard(null); });
    return () => stop.abort();
  }, [read, itemId, page]);
  const marks = useMemo(() => {
    const out = new Map<string, BoardMark>();
    const held = new Set(paths.flatMap((path) => graph.placed.get(path)?.ids ?? []));
    for (const card of board?.cards ?? []) {
      if (held.has(card.id) || paths.some((path) => cardHoldsPath(card.path, path))) out.set(card.id, { tone: 'answer' });
    }
    return out;
  }, [board, graph.placed, paths.join('\n')]);
  if (!board) return null;
  const go = (next: string[]) => { setTrail(next); setPage(0); setSelected(null); };
  return <section class="icp-map" aria-label={t('import_center.products.map')}>
    <BoardView board={board} selected={selected} marks={marks} dimUnmarked={marks.size > 0}
      onSelect={setSelected} onOpen={(id) => go([...trail, id])} onUp={() => go(trail.slice(0, -1))}
      onLink={() => {}} onPage={setPage}
      onCrumb={(id) => { const at = trail.indexOf(id); go(at < 0 ? [] : trail.slice(0, at + 1)); }} />
  </section>;
}
