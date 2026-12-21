// Discover follows the import assignment. The repository's latest analysis can belong to another job.
import { create } from '@bufbuild/protobuf';
import {
  ArchitectureAreaKind as Area, ArchitectureBasis as Basis, ArchitectureBoardSchema, ArchitectureCardSchema, ArchitectureItemKind as Kind, ArchitectureLinkSchema,
  ArchitectureJobSchema, ArchitectureJobState, ArchitectureLinkKind as Link,
  type ArchitectureBoard, type ArchitectureGraph, type ArchitectureState,
} from '@lgtm/api/architecture';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { go } from '../../lib';
import { architectureOffered, graphReader, watchArchitecture } from '../../server/architecture';
import { captureSession } from '../../server/sync';
import type { Project, State } from '../../types';
import { t } from '../../texts';
import { BoardView } from '../architecture/board';
import { HOME, placeAddress, type Place } from '../architecture/place';

function preview(name: string, products: string[]) {
  const root = { id: 'sys', kind: Kind.SYSTEM, label: name };
  // The product question can arrive before the first saved board. It establishes
  // boundaries, but gives no evidence of calls between products.
  return create(ArchitectureBoardSchema, {
    focus: root, breadcrumbs: [root], pages: 1,
    cards: products.length ? products.map((label, i) => ({ id: 'a:' + i, kind: Kind.AREA, label })) : [root],
  });
}

function sampleMap(project: Project, name: string, jobId: string, tick: number) {
  const billing = project.id === 'importbilling';
  const atlas = project.id === 'importatlas';
  const products = billing ? ['Billing API', 'Invoice worker'] : atlas ? ['Documentation site', 'SDK samples', 'API reference']
    : ['Web app', 'Server', 'Client', 'Command line'];
  const board = preview(name, products);
  const additions = billing ? ['Payments', 'Invoice templates', 'Accounts'] : atlas ? ['Markdown parser', 'Theme'] : ['Contracts', 'Workflows'];
  board.cards.forEach((card, i) => {
    card.areaKind = i === 0 ? (billing ? Area.SERVICE : Area.INTERFACE) : Area.WORKER;
    card.entryPoint = true;
  });
  const visible = billing ? tick + 1 : additions.length;
  additions.slice(0, visible).forEach((label, i) => {
    board.cards.push(create(ArchitectureCardSchema, { id: 'a:lib' + i, kind: Kind.AREA, label, areaKind: Area.LIBRARY }));
  });
  board.cards.slice(products.length).forEach((card, i) => {
    const inferred = billing && i === 1;
    board.links.push(create(ArchitectureLinkSchema, {
      from: board.cards[i % products.length]!.id, to: card.id, connections: 1,
      basis: inferred ? Basis.INFERRED : Basis.OBSERVED,
      parts: [{ kind: Link.IMPORT, observed: inferred ? 0 : 1, inferred: inferred ? 1 : 0 }],
    }));
  });
  const job = create(ArchitectureJobSchema, {
    id: jobId, repositoryId: project.repo, state: billing ? ArchitectureJobState.RUNNING : ArchitectureJobState.SUCCEEDED,
    filesTotal: billing ? 1180 : atlas ? 640 : 2310, filesDone: billing ? 412 + tick * 94 : atlas ? 640 : 2310,
    activity: ['Reading services/payments', 'Reading templates/invoices', 'Reading packages/accounts'][tick],
  });
  return { board, job, products, tools: billing ? ['Go', 'Docker Compose'] : atlas ? ['pnpm', 'Vite'] : ['Go', 'pnpm', 'Vite'] };
}

export function useDiscoveryMap(s: State, project: Project, name: string, jobId: string, single: boolean) {
  const real = s.server.agentMode;
  const scope = real ? captureSession() : null;
  const [state, setState] = useState<ArchitectureState>();
  const [saved, setSaved] = useState<{ board: ArchitectureBoard; graph: ArchitectureGraph }>();
  const [error, setError] = useState('');
  const [unavailable, setUnavailable] = useState('');
  const [tick, setTick] = useState(0);
  useEffect(() => {
    if (!real && project.id === 'importbilling' && tick < 2) {
      const timer = setTimeout(() => setTick(tick + 1), 900);
      return () => clearTimeout(timer);
    }
  }, [real, project.id, tick]);
  useEffect(() => {
    if (!scope || !jobId || !architectureOffered()) return;
    return watchArchitecture(scope, project.repo, value => { setState(value); setError(''); }, setError);
  }, [scope, project.repo, jobId]);

  const job = jobId && state?.job?.id === jobId ? state.job : undefined;
  const info = jobId && state && [state.graph, ...state.history].find(g => g?.jobId === jobId);
  const graphId = info ? info.id : '';
  const rootId = info ? info.rootId : '';
  useEffect(() => {
    if (!scope || !graphId) return;
    setUnavailable('');
    const reader = graphReader(scope, graphId);
    let current = true;
    Promise.all([reader.board({ itemId: rootId, page: 0, hiddenKinds: [], hiddenStatuses: [] }), reader.graph(project.repo)])
      .then(([board, graph]) => { if (current) setSaved({ board, graph }); })
      .catch(() => { if (current) setUnavailable(graphId); });
    return () => { current = false; };
  }, [scope, project.repo, graphId, rootId]);

  const sample = useMemo(() => real ? null : sampleMap(project, name, jobId, tick), [real, project.id, name, jobId, tick]);
  const match = graphId && saved?.graph.info?.id === graphId ? saved : undefined;
  const options = s.requests.findLast(r => r.project === project.id && r.importChoice === 'products')?.options;
  const labelsOffered = project.importChoices?.find(c => c.kind === 'products')?.productLabels;
  const products = sample?.products ?? (single ? [match?.graph.info?.title || name]
    : options?.length ? options.map(o => o.label) : labelsOffered ?? []);
  const board = sample?.board ?? match?.board ?? preview(name, products);
  const cards = [...board.cards, ...board.uses, ...board.usedBy];
  const labels = new Map(cards.map(c => [c.id, c.label]));
  if (board.focus) labels.set(board.focus.id, board.focus.label);
  const uncertain = board.links.filter(l => l.basis === Basis.INFERRED).map(l => ({
    label: `${labels.get(l.from)} → ${labels.get(l.to)}`, detail: l.label || t('import_center.discover.inferred'),
  }));
  const packages = cards.filter(c => c.areaKind === Area.LIBRARY || c.detailKind === 'package').length;
  const entries = match?.graph.entryPoints.length ?? cards.filter(c => c.entryPoint).length;
  const path = (place: Partial<Place> = {}) => placeAddress(`/r/${project.repo}/design/architecture`, new URLSearchParams(), { ...HOME, graph: graphId, ...place });
  const missing = graphId ? unavailable === graphId : real && !!state && !!jobId &&
    project.importDiscovery?.some(p => p.part === 'architecture' && (p.state === 'mapped' || p.state === 'reused'));
  return { board, products, tools: sample?.tools ?? [], entries, packages, uncertain, path, job: sample?.job ?? job,
    error: missing ? t('import_center.discover.unavailable') : error };
}

export function DiscoveryMap({ map }: { map: ReturnType<typeof useDiscoveryMap> }) {
  const [selected, select] = useState<string | null>(null);
  const [link, setLink] = useState<{ from: string; to: string } | null>(null);
  return <div class="dc-map" role="region" aria-label={t('import_center.discover.map')}>
    <BoardView board={map.board} selected={selected} selectedLink={link}
      onSelect={id => { setLink(null); select(id); }} onOpen={focus => go(map.path({ focus }))}
      onUp={() => go(map.path())} onCrumb={focus => go(map.path({ focus }))} onPage={page => go(map.path({ page }))}
      onLink={(from, to) => {
        if (map.board.graphId) go(map.path({ from, to }));
        else { select(null); setLink({ from, to }); }
      }} />
    {map.error && <p class="dc-error" role="status">{map.error}</p>}
  </div>;
}
