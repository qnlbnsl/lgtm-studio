// The map beside the product cards: the repository's architecture graph, with the parts of the products drawn bold and
// everything else quiet. It reads the saved graph of the repository and starts nothing. Without a server, a graph or a
// reply, it draws nothing, and the step shows the cards alone.
//
// The Discover step draws the same graph while it is built. This map only reads the saved one and shows the root board.
import { useEffect, useMemo, useState } from 'preact/hooks';
import type { ArchitectureBoard } from '@lgtm/api/architecture';
import { BoardView, type BoardMark } from '../architecture/board';
import { graphReader, watchArchitecture } from '../../server/architecture';
import { captureSession } from '../../server/sync';
import { t } from '../../texts';
import { cardHoldsPath } from './products-paths';

const ROOT = { itemId: '', page: 0, hiddenKinds: [], hiddenStatuses: [] };

/** The saved root board of a repository's graph, or null while there is none. */
function useRootBoard(repositoryId: string): ArchitectureBoard | null {
  const [scope] = useState(captureSession);
  const [graphId, setGraphId] = useState('');
  const [board, setBoard] = useState<ArchitectureBoard | null>(null);
  useEffect(() => {
    if (!scope) return undefined;
    return watchArchitecture(scope, repositoryId, (state) => setGraphId(state.graph?.id ?? ''), () => setGraphId(''));
  }, [scope, repositoryId]);
  useEffect(() => {
    if (!scope || !graphId) { setBoard(null); return undefined; }
    const stop = new AbortController();
    graphReader(scope, graphId).board(ROOT, stop.signal).then((next) => { if (!stop.signal.aborted) setBoard(next); }, () => { if (!stop.signal.aborted) setBoard(null); });
    return () => stop.abort();
  }, [scope, graphId]);
  return board;
}

/** The map, with the cards that hold a path of `paths` marked. Null when the repository has no saved graph. */
export function ProductsMap({ repositoryId, paths }: { repositoryId: string; paths: readonly string[] }) {
  const board = useRootBoard(repositoryId);
  const marks = useMemo(() => {
    const out = new Map<string, BoardMark>();
    for (const card of board?.cards ?? []) if (paths.some((path) => cardHoldsPath(card.path, path))) out.set(card.id, { tone: 'answer' });
    return out;
  }, [board, paths.join('\n')]);
  if (!board) return null;
  return <section class="icp-map" aria-label={t('import_center.products.map')}>
    <BoardView board={board} selected={null} marks={marks} dimUnmarked={marks.size > 0}
      onSelect={() => {}} onOpen={() => {}} onUp={() => {}} onLink={() => {}} onPage={() => {}} onCrumb={() => {}} />
  </section>;
}
