// The Products map reads one saved board at a time. The server places all components in the same
// response, so toggling a product never starts a search or mixes marks from different graph versions.
import { create } from '@bufbuild/protobuf';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { ArchitectureAreaKind, ArchitectureBoardSchema, ArchitectureCardSchema, ArchitectureItemKind as Kind, type ArchitectureBoard } from '@lgtm/api/architecture';
import { BoardView, type BoardMark } from '../architecture/board';
import { graphReader, watchArchitecture, type BoardQuery } from '../../server/architecture';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import { cardHoldsPath } from './products-paths';

/** Where a path of a product sits on the map: the ids of every item that holds it, and the nearest area that names it. */
export interface Placed { ids: string[]; role: string }

const sampleCard = (path: string) => create(ArchitectureCardSchema, { id: path, kind: Kind.AREA, areaKind: ArchitectureAreaKind.UNSPECIFIED, label: path, path });

/** A board for sample mode: one card for each top folder or file that a product names. */
export function sampleBoard(paths: readonly string[]): ArchitectureBoard {
  const tops = [...new Set(paths.map((path) => path.split('/')[0]!))];
  return create(ArchitectureBoardSchema, { graphId: 'sample', cards: tops.map(sampleCard), pages: 1 });
}

interface Place { graphId: string; trail: string[]; page: number }
const root = (graphId: string): Place => ({ graphId, trail: [], page: 0 });

export function useProductsGraph(repositoryId: string, paths: string[], sample: boolean) {
  const [scope] = useState(captureSession);
  const [{ graphId, correctionsVersion }, setGraph] = useState({ graphId: sample ? 'sample' : '', correctionsVersion: 0n });
  const [place, setPlace] = useState(() => root(graphId));
  const [loaded, setLoaded] = useState<{ query: BoardQuery; board: ArchitectureBoard } | null>(null);
  useEffect(() => {
    if (sample || !scope) return;
    return watchArchitecture(scope, repositoryId,
      (state) => setGraph({ graphId: state.graph?.id ?? '', correctionsVersion: state.correctionsVersion }),
      () => setGraph({ graphId: '', correctionsVersion: 0n }));
  }, [scope, repositoryId, sample]);

  // A saved graph can replace every area. Start at its root before issuing the first board read.
  const { trail, page } = place.graphId === graphId ? place : root(graphId);
  const itemId = trail.at(-1) ?? '';
  const query = useMemo<BoardQuery>(() => ({
    itemId, page, hiddenKinds: [], hiddenStatuses: [], componentPaths: paths, correctionsVersion,
  }), [graphId, correctionsVersion, itemId, page, JSON.stringify(paths)]);
  useEffect(() => {
    if (sample || !scope || !graphId) return;
    const stop = new AbortController();
    graphReader(scope, graphId).board(query, stop.signal).then((board) => {
      if (!stop.signal.aborted) setLoaded({ query, board });
    }, () => {
      if (!stop.signal.aborted && itemId) setPlace(root(graphId));
    });
    return () => stop.abort();
  }, [scope, sample, graphId, query]);
  const board = useMemo(() => sample ? sampleBoard(paths) : loaded?.query === query ? loaded.board : null, [sample, query, loaded]);
  const placed = useMemo(() => {
    const result = new Map<string, Placed>();
    if (!board) return result;
    paths.forEach((path, i) => {
      if (sample) {
        result.set(path, { ids: board.cards.filter((card) => cardHoldsPath(card.path, path)).map((card) => card.id), role: '' });
      } else {
        const match = board.components[i];
        if (match) result.set(path, { ids: match.itemIds, role: match.areaLabel });
      }
    });
    return result;
  }, [board, sample, query]);
  const go = (trail: string[], page = 0) => setPlace({ graphId, trail, page });
  return { board, placed, trail, go };
}

export function ProductsMap({ graph, paths }: { graph: ReturnType<typeof useProductsGraph>; paths: readonly string[] }) {
  const [selected, setSelected] = useState<string | null>(null);
  const { board, placed, trail, go } = graph;
  if (!board) return null;
  const marks = new Map<string, BoardMark>();
  for (const path of paths) for (const id of placed.get(path)?.ids ?? []) marks.set(id, { tone: 'answer' });
  const open = (next: string[]) => { setSelected(null); go(next); };
  return <section class="icp-map" aria-label={t('import_center.products.map')}>
    <BoardView board={board} selected={selected} marks={marks} dimUnmarked="always"
      onSelect={setSelected} onOpen={(id) => open([...trail, id])} onUp={() => open(trail.slice(0, -1))}
      onPage={(page) => go(trail, page)}
      onCrumb={(id) => { const at = trail.indexOf(id); open(at < 0 ? [] : trail.slice(0, at + 1)); }} />
  </section>;
}
