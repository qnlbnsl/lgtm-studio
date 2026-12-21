// Discover follows the import assignment. The repository's latest analysis can belong to another job.
import { create } from '@bufbuild/protobuf';
import {
  ArchitectureAreaKind as Area, ArchitectureBasis as Basis, ArchitectureBoardSchema, ArchitectureCardSchema, ArchitectureItemKind as Kind, ArchitectureLinkSchema,
  ArchitectureJobSchema, ArchitectureJobState, ArchitectureLinkKind as Link,
  type ArchitectureBoard, type ArchitectureGraph, type ArchitecturePreview, type ArchitectureState,
} from '@lgtm/api/architecture';
import { useEffect, useMemo, useState } from 'preact/hooks';
import { go } from '../../lib';
import { architectureOffered, graphReader, watchArchitecture } from '../../server/architecture';
import { captureSession } from '../../server/sync';
import type { Project, State } from '../../types';
import { t } from '../../texts';
import { sampleFiles, sampleProducts } from './discovery-sample';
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

// A running scan has observed imports, but no reviewed boundaries or graph address.
export function scanBoard(name: string, facts: ArchitecturePreview) {
  const board = preview(name, []);
  board.cards = [];
  const files = new Map(facts.files.map(f => [f.path, f]));
  const ids = new Map<string, string>();
  const card = (label: string) => {
    const known = ids.get(label);
    if (known) return known;
    const file = files.get(label);
    const id = 'preview:' + ids.size;
    ids.set(label, id);
    board.cards.push(create(ArchitectureCardSchema, {
      id, label, path: file?.path, kind: file ? Kind.FILE : Kind.AREA, entryPoint: file?.entryPoint,
    }));
    return id;
  };
  for (const file of files.values()) {
    const from = card(file.path);
    for (const target of file.imports) {
      const to = card(target);
      if (from !== to) board.links.push(create(ArchitectureLinkSchema, {
        from, to, connections: 1, basis: Basis.OBSERVED, parts: [{ kind: Link.IMPORT, observed: 1 }],
      }));
    }
  }
  return board;
}

function sampleMap(project: Project, name: string, jobId: string, tick: number) {
  const billing = project.id === 'importbilling';
  const atlas = project.id === 'importatlas';
  const fresh = jobId === 'sample-' + project.id;
  const scanning = fresh && project.importDiscovery?.some(part => part.state === 'working');
  const products = fresh ? sampleProducts.map(p => p.label) : billing ? ['Billing API', 'Invoice worker'] : atlas ? ['Documentation site', 'SDK samples', 'API reference']
    : ['Web app', 'Server', 'Client', 'Command line'];
  const board = preview(name, products);
  const additions = fresh ? ['UI kit', 'SDK'] : billing ? ['Payments', 'Invoice templates', 'Accounts'] : atlas ? ['Markdown parser', 'Theme'] : ['Contracts', 'Workflows'];
  board.cards.forEach((card, i) => {
    card.areaKind = i === 0 ? (billing ? Area.SERVICE : Area.INTERFACE) : Area.WORKER;
    card.entryPoint = true;
  });
  const visible = scanning ? 1 : billing ? tick + 1 : additions.length;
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
  const filesTotal = fresh ? sampleFiles : billing ? 1180 : atlas ? 640 : 2310;
  const job = create(ArchitectureJobSchema, {
    id: jobId, repositoryId: project.repo, state: billing || scanning ? ArchitectureJobState.RUNNING : ArchitectureJobState.SUCCEEDED,
    filesTotal, filesDone: scanning ? 412 : billing ? 412 + tick * 94 : filesTotal,
    activity: scanning ? 'Reading apps/web' : ['Reading services/payments', 'Reading templates/invoices', 'Reading packages/accounts'][tick],
  });
  return { board, job, products, tools: billing ? ['Go', 'Docker Compose'] : atlas ? ['pnpm', 'Vite'] : ['Go', 'pnpm', 'Vite'] };
}

// Both steps follow the assignment even if a different analysis becomes the latest one.
export function useImportScan(real: boolean, repositoryId: string, jobId: string) {
  const scope = real ? captureSession() : null;
  const [snapshot, setSnapshot] = useState<{ scope: typeof scope; state: ArchitectureState }>();
  const [error, setError] = useState('');
  const state = snapshot?.scope === scope && snapshot.state.repositoryId === repositoryId ? snapshot.state : undefined;
  useEffect(() => {
    setError('');
    if (!scope || !jobId || !architectureOffered()) return;
    return watchArchitecture(scope, repositoryId, value => { setSnapshot({ scope, state: value }); setError(''); }, setError);
  }, [scope, repositoryId, jobId]);

  const job = jobId && state?.job?.id === jobId ? state.job : undefined;
  const info = jobId && state ? [state.graph, ...state.history].find(g => g?.jobId === jobId) : undefined;
  return { scope, state, job, info, error };
}

export function useDiscoveryMap(s: State, project: Project, name: string, jobId: string, single: boolean) {
  const real = !!s.server.agentMode;
  const { scope, state, job, info, error } = useImportScan(real, project.repo, jobId);
  const [saved, setSaved] = useState<{ scope: typeof scope; board: ArchitectureBoard; graph: ArchitectureGraph }>();
  const [unavailable, setUnavailable] = useState('');
  const [tick, setTick] = useState(0);
  useEffect(() => {
    if (!real && project.id === 'importbilling' && tick < 2) {
      const timer = setTimeout(() => setTick(tick + 1), 900);
      return () => clearTimeout(timer);
    }
  }, [real, project.id, tick]);
  const graphId = info ? info.id : '';
  const rootId = info ? info.rootId : '';
  useEffect(() => {
    if (!scope || !graphId) return;
    setUnavailable('');
    const reader = graphReader(scope, graphId);
    let current = true;
    let delay = 250;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = async () => {
      try {
        const [board, graph] = await Promise.all([
          reader.board({ itemId: rootId, page: 0, hiddenKinds: [], hiddenStatuses: [] }), reader.graph(project.repo),
        ]);
        if (!current) return;
        if (board.graphId !== graphId || graph.info?.id !== graphId) throw new Error('Unexpected architecture graph');
        setSaved({ scope, board, graph });
        setUnavailable('');
      } catch {
        if (!current || !scope.isCurrent()) return;
        setUnavailable(graphId);
        timer = setTimeout(read, delay);
        delay = Math.min(delay * 2, 8000);
      }
    };
    void read();
    return () => { current = false; clearTimeout(timer); };
  }, [scope, project.repo, graphId, rootId]);

  const assignment = project.importDiscovery?.find(p => p.part === 'architecture');
  const sample = useMemo(() => real || !assignment ? null : sampleMap(project, name, jobId, tick), [real, project.id, name, jobId, tick, assignment?.state]);
  const match = graphId && saved?.scope === scope && saved.graph.info?.id === graphId ? saved : undefined;
  const options = s.requests.findLast(r => r.project === project.id && r.importChoice === 'products')?.options;
  const labelsOffered = project.importChoices?.find(c => c.kind === 'products')?.productLabels;
  const products = sample?.products ?? (single ? [match?.graph.info?.title || name]
    : options?.length ? options.map(o => o.label) : labelsOffered ?? []);
  const board = sample?.board ?? match?.board ?? (job?.preview?.files.length ? scanBoard(name, job.preview) : preview(name, products));
  const cards = [...board.cards, ...board.uses, ...board.usedBy];
  const labels = new Map(cards.map(c => [c.id, c.label]));
  if (board.focus) labels.set(board.focus.id, board.focus.label);
  const uncertain = board.links.filter(l => l.basis === Basis.INFERRED).map(l => ({
    label: `${labels.get(l.from)} → ${labels.get(l.to)}`, detail: l.label || t('import_center.discover.inferred'),
  }));
  const packages = sample ? cards.filter(c => c.areaKind === Area.LIBRARY).length : match?.graph.packageCount ?? '–';
  const entries = match?.graph.entryPoints.length ?? cards.filter(c => c.entryPoint).length;
  const path = (place: Partial<Place> = {}) => match ? placeAddress(`/r/${project.repo}/design/architecture`, new URLSearchParams(), { ...HOME, graph: graphId, ...place }) : '';
  const missing = graphId ? unavailable === graphId : real && (!!state || !jobId || !architectureOffered()) &&
    project.importDiscovery?.some(p => p.part === 'architecture' && (p.state === 'mapped' || p.state === 'reused'));
  return { board, products, tools: sample?.tools ?? match?.graph.toolchains ?? [], entries, packages, uncertain, path,
    available: !!sample || !!match, job: sample?.job ?? job,
    error: missing ? t('import_center.discover.unavailable') : error };
}

export function DiscoveryMap({ map }: { map: ReturnType<typeof useDiscoveryMap> }) {
  const [selected, select] = useState<string | null>(null);
  const [link, setLink] = useState<{ from: string; to: string } | null>(null);
  const open = (place: Partial<Place> = {}) => {
    const path = map.path(place);
    if (path) go(path);
  };
  return <div class="dc-map" role="region" aria-label={t('import_center.discover.map')}>
    <BoardView board={map.board} selected={selected} selectedLink={link}
      onSelect={id => { setLink(null); select(id); }} onOpen={focus => open({ focus })}
      onUp={() => open()} onCrumb={focus => open({ focus })} onPage={page => open({ page })}
      onLink={(from, to) => {
        if (map.board.graphId) open({ from, to });
        else { select(null); setLink({ from, to }); }
      }} />
    {map.error && <p class="dc-error" role="status">{map.error}</p>}
  </div>;
}
