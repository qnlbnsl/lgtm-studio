// The sample Architecture graph: its model, and the boards, items and connections computed from it.
//
// The owner decided on 2026-12-15 that the server computes one bounded board at a time. The mock
// server follows the same rule, so that drilling works anywhere in the sample. A graph is a tree of
// items (the system, areas, folders, files, symbols, endpoints, stores and externals) and a list of
// single connections between the deepest items. Every board, item and link is computed from those
// two lists. Nothing here is written per board.
//
// The limits are the limits of the real server in src/server/internal/architecture/graph/api.go.
// This file uses no file, no network and no Node API.
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import {
  ArchitectureAreaKind as AreaKind, ArchitectureBasis as Basis, ArchitectureCorrectionKind as CorrectionKind,
  ArchitectureExportFormat as ExportFormat, ArchitectureItemKind as Kind, ArchitectureLinkKind as LinkKind,
  ArchitectureStatus as Status, type ArchitectureExportContents,
} from '@lgtm/api/architecture';
import { exportSentence, type PageInput } from './architecture-page-data.ts';

/** The most cards inside the focus on one page of a board. */
export const MAX_BOARD_CARDS = 48;
/** The most items of one focused board, as on the server. */
export const MAX_FOCUSED_CARDS = 48;
/** The most cards on each side of the focus. */
export const MAX_OUTSIDE_CARDS = 12;
/** The number of own files above which an area groups them into folders. */
export const FOLDER_THRESHOLD = 24;
/** The most results of a search. */
export const MAX_HITS = 40;
/** The most single connections on one page of a link. */
export const CONNECTION_PAGE = 50;
/** The most neighbours on each side of an item. */
export const MAX_NEIGHBORS = 30;
/** The identifier of the system view. */
export const ROOT = 'sys';

// ---- the model that a sample is written in --------------------------------------------------

export interface ModelNode {
  id: string; kind: Kind; parent: string; label: string; summary: string;
  details?: string; technical?: string; path?: string; areaKind?: AreaKind; status?: Status; method?: string; address?: string;
  language?: string; lines?: number; entry?: boolean; detailKind?: string; line?: number; endLine?: number;
  process?: string; describedBy?: string; notes?: string[];
  /** True when the item changed what it offers since the agent described it. */
  outdated?: boolean;
  /** The full name of the remote procedure that an endpoint handles, such as /shop.v1.OrderService/PlaceOrder. */
  procedure?: string;
  /** True for a package that the dedicated agent of the repository marked as an outside service. The label is the service's name. */
  service?: boolean;
}
export interface ModelEdge {
  from: string; to: string; kind: LinkKind; inferred?: boolean; label?: string;
  /** Where the source shows the connection. The path is the file of `from` when it is left out. */
  path?: string; line?: number; note?: string; statedBy?: string; reason?: string;
}
export interface ModelFlow { id: string; title: string; description: string; origin: string; steps: { item: string; note: string }[] }
export interface ModelFinding {
  id: string; kind: string; severity: number; title: string; detail: string; items: string[];
  evidence?: { path: string; line?: number; note?: string }[];
}
export interface GraphModel {
  title: string; summary: string; branch: string;
  nodes: ModelNode[]; edges: ModelEdge[];
  processes: { id: string; label: string; kind: string; entryPath: string }[];
  tour: { item: string; title: string; note: string }[];
  flows: ModelFlow[];
  entryPoints: { item: string; kind: string }[];
  screens: { item: string; route: string }[];
  findings: ModelFinding[];
  /** Tracked files that no card draws, by category. */
  unmapped: { category: string; files: number; lines: number }[];
  /** Source files that no area claims. */
  unassigned: number;
  gaps: { kind: string; sentence: string; count: number; paths: string[] }[];
  partial?: boolean;
  /** Web requests that no endpoint of the repository answers. Another repository may answer them in a combined view. */
  requests?: ModelRequest[];
  /**
   * Remote procedure calls, named by their full procedure, that no handler of the repository answers. The scan keeps the
   * full name only when the call reached a copy of the contract exactly. Another repository may handle them in a combined view.
   */
  procedureCalls?: ModelProcedureCall[];
}
/** One web request of a file that no endpoint of its own repository answers. */
export interface ModelRequest { from: string; method: string; address: string; line: number }
/** One remote procedure call of a file that no handler of its own repository answers. */
export interface ModelProcedureCall { from: string; procedure: string; address: string; line: number }

const LANGUAGES: Record<string, string> = {
  ts: 'typescript', tsx: 'tsx', js: 'javascript', go: 'go', sql: 'sql', py: 'python', proto: 'proto', sh: 'shell', css: 'css', html: 'html',
};

/** A small set of calls for writing a model by hand. Each call returns the identifier of the item it added. */
export function graphBuilder(head: Pick<GraphModel, 'title' | 'summary' | 'branch'>) {
  const model: GraphModel = {
    ...head, nodes: [{ id: ROOT, kind: Kind.SYSTEM, parent: '', label: head.title, summary: head.summary }], edges: [],
    processes: [], tour: [], flows: [], entryPoints: [], screens: [], findings: [], unmapped: [], unassigned: 0, gaps: [],
  };
  const add = (node: ModelNode): string => { model.nodes.push(node); return node.id; };
  const areaId = (id: string) => (id ? 'a:' + id : ROOT);
  return {
    model,
    area: (id: string, parent: string, label: string, areaKind: AreaKind, summary: string, more: Partial<ModelNode> = {}) =>
      add({ id: 'a:' + id, kind: Kind.AREA, parent: areaId(parent), label, areaKind, summary, describedBy: 'agent', ...more }),
    file: (area: string, path: string, label: string, summary: string, lines: number, more: Partial<ModelNode> = {}) =>
      add({ id: 'f:' + path, kind: Kind.FILE, parent: areaId(area), label, summary, path, lines, language: LANGUAGES[path.split('.').at(-1)!] ?? '', ...more }),
    symbol: (path: string, name: string, detailKind: string, line: number, summary: string, more: Partial<ModelNode> = {}) =>
      add({ id: `s:${path}#${name}`, kind: Kind.SYMBOL, parent: 'f:' + path, label: name, summary, path, detailKind, line, ...more }),
    endpoint: (path: string, method: string, address: string, line: number, summary: string, more: Partial<ModelNode> = {}) =>
      add({ id: `e:${method} ${address}`, kind: Kind.ENDPOINT, parent: 'f:' + path, label: `${method} ${address}`, summary, path, method, address, line, ...more }),
    store: (area: string, name: string, detailKind: string, label: string, summary: string, more: Partial<ModelNode> = {}) =>
      add({ id: 't:' + name, kind: Kind.STORE, parent: areaId(area), label, summary, detailKind, ...more }),
    external: (name: string, label: string, summary: string, more: Partial<ModelNode> = {}) =>
      add({ id: 'x:' + name, kind: Kind.EXTERNAL, parent: ROOT, label, summary, detailKind: 'service', ...more }),
    link: (from: string, to: string, kind: LinkKind, more: Partial<ModelEdge> = {}) => { model.edges.push({ from, to, kind, ...more }); },
  };
}
const isSatellite = (node: { kind: Kind }): boolean => node.kind === Kind.STORE || node.kind === Kind.EXTERNAL;
/** The identifier of a symbol, for the links of a model. */
export const sym = (path: string, name: string): string => `s:${path}#${name}`;

// ---- what a reader of a graph returns: the fields of the generated messages -------------------

export interface Card {
  id: string; kind: Kind; label: string; summary: string; path: string; areaKind: AreaKind; status: Status; method: string;
  address: string; language: string; children: number; files: number; lines: number; entryPoint: boolean; changed: number;
  findings: number; corrected: boolean; detailKind: string; line: number; process: string; technical: string;
  /** True for every card of a blueprint: a part that is planned and that no code holds yet. */
  planned: boolean;
  /** What the newest task that changed a file inside the item did, and that task. Empty when no task explains a change. */
  changeNote: string; changeTaskId: string;
  /** True for a package that the dedicated agent of its repository marked as an outside service. */
  service: boolean;
}
export interface LinkPart { kind: LinkKind; observed: number; inferred: number }
export interface Link { from: string; to: string; parts: LinkPart[]; basis: Basis; label: string; crossesProcess: boolean; connections: number }
export interface Crumb { id: string; label: string; kind: Kind }
export interface Board {
  graphId: string; focus: Card; breadcrumbs: Crumb[]; cards: Card[]; usedBy: Card[]; uses: Card[]; links: Link[];
  moreCards: number; moreUsedBy: number; moreUses: number; page: number; pages: number;
}
export interface Evidence { path: string; line: number; endLine: number; revision: string; note: string }
export interface Neighbor { card: Card; parts: LinkPart[]; basis: Basis; crossesProcess: boolean }
export interface Correction {
  id: string; kind: CorrectionKind; itemId: string; toItemId: string; text: string; status: Status; linkKind: LinkKind;
  createdAt?: ReturnType<typeof timestampFromMs>; applied: boolean;
  /** The steps of a saved flow. */
  steps?: { itemId: string; note: string }[];
  /** True when the item changed what it offers since the correction was written. */
  needsReview?: boolean;
  /** The flow of a changed step, and the position from zero of a changed step or stop of the tour. */
  flowId?: string;
  step?: number;
  /** The title of a changed stop of the tour. */
  title?: string;
}
export interface FlowStep {
  itemId: string; note: string; basis: Basis; linkKind: LinkKind; crossesProcess: boolean; evidence: Evidence[]; label: string; process: string;
  /** The correction of the person that changed the step. */
  correctionId?: string;
}
export interface TourStop { itemId: string; title: string; note: string; correctionId?: string }

/**
 * The step that a correction of a flow or of the tour changes, as the server finds it: the step at the position of the
 * correction when it still shows the item, or else the only step that shows the item. Minus one when none or several fit.
 */
export function stepAt(items: readonly string[], position: number, item: string): number {
  if (items[position] === item) return position;
  const found = items.flatMap((one, at) => (one === item ? [at] : []));
  return found.length === 1 ? found[0]! : -1;
}
export interface Flow { id: string; title: string; description: string; steps: FlowStep[]; origin: string; correctionId?: string; droppedSteps?: number }
export interface Finding { id: string; kind: string; severity: number; title: string; detail: string; itemIds: string[]; evidence: Evidence[]; dismissed?: boolean; dismissalId?: string }
export interface Item {
  card: Card; details: string; breadcrumbs: Crumb[]; evidence: Evidence[]; usedBy: Neighbor[]; uses: Neighbor[];
  usedByTotal: number; usesTotal: number; endpoints: Card[]; symbols: Card[]; findings: Finding[]; corrections: Correction[];
  notes: string[]; openPath: string; openLine: number; flowIds: string[]; describedBy: string; descriptionOutdated: boolean;
}
export interface Connection {
  from: Card; to: Card; kind: LinkKind; basis: Basis; label: string; evidence: Evidence[]; statedBy: string; reason: string; crossesProcess: boolean;
}
export interface ConnectionPage { connections: Connection[]; total: number; from: Card; to: Card }
export interface Hit { card: Card; boardId: string; breadcrumbs: Crumb[] }
export interface Change { itemId: string; path: string; change: string; areaId: string; taskId: string; note: string; route: string }
/** A task of a team that explains recent changes, as the task's own record says. */
export interface Work { taskId: string; label: string; title: string; asked: string; done: string; commits: string[]; changes: number }
// The messages that only pass through are kept loose: a fixture file holds them in their JSON form.
export type GraphInfo = Record<string, unknown> & { id: string; repositoryId: string; revision: string; rootId: string; title: string };
export type GraphSummary = Record<string, unknown> & { info: GraphInfo; flows: Flow[]; recentChanges: Change[]; recentWork: Work[]; corrections: Correction[] };
export interface ExportFile { fileName: string; mediaType: string; data: Uint8Array }

interface Placement { itemIds: string[]; areaLabel: string }

/** Match files in the saved tree, including those outside the current page and outside ranked search. */
export function componentPlacements(board: Board, paths: string[], files: { path: string; chain: Crumb[] }[]): Placement[] {
  const visible = new Set([...board.cards, ...board.usedBy, ...board.uses].map((card) => card.id));
  return paths.map((path) => {
    const ids = new Set<string>();
    let areaLabel = '';
    for (const file of files) {
      if (file.path !== path && !file.path.startsWith(path + '/')) continue;
      for (const item of file.chain) {
        if (item.kind === Kind.AREA || visible.has(item.id)) ids.add(item.id);
        if (item.kind === Kind.AREA && !areaLabel) areaLabel = item.label;
      }
    }
    return { itemIds: [...ids], areaLabel };
  });
}

/** What the service reads from one saved graph. It mirrors the Reader of the real server. */
export interface GraphReader {
  info(): GraphInfo;
  summary(): GraphSummary;
  has(itemId: string): boolean;
  /** One board. An empty item is the system view. Undefined when the graph holds no such item. */
  board(itemId: string, page: number, hiddenKinds: LinkKind[], hiddenStatuses: Status[]): Board | undefined;
  /** One board of exactly some items, in order, and the connections among them. Undefined when none is held. */
  focusedBoard(itemIds: string[], hiddenKinds: LinkKind[], hiddenStatuses: Status[]): Board | undefined;
  item(itemId: string): Item | undefined;
  connection(from: string, to: string, page: number): ConnectionPage | undefined;
  components(board: Board, paths: string[]): Placement[];
  search(query: string, kinds: Kind[]): { hits: Hit[]; total: number };
  /** A path of connections between two items as a flow, or undefined. */
  path(from: string, to: string): Flow | undefined;
  /** The file of one format. The JSON file names a task only when the contents choose the recent work. */
  export(format: ExportFormat, contents?: ArchitectureExportContents): ExportFile;
  /** What an exported page draws: the items in the order of the tree, the connections, the tour and the lists. */
  pageInput(): PageInput;
  /** The number of files that the graph draws. */
  files(): number;
  /** The unanswered calls, the web endpoints and the procedure handlers, each with its card of the system view, for a combined view. */
  systemFacts(): SystemFacts;
}

/** What a combined view of several repositories reads from one graph. */
export interface SystemFacts {
  requests: { method: string; address: string; path: string; line: number; card: string; process: string }[];
  endpoints: { item: string; card: string; label: string; method: string; address: string; process: string }[];
  calls: { procedure: string; address: string; path: string; line: number; card: string; process: string }[];
  handlers: { procedure: string; item: string; card: string; label: string; process: string }[];
}

/** Where a graph belongs and what was scanned. */
export interface GraphMeta {
  id: string; repositoryId: string; jobId: string; createdAt: number; revision: string; agentReviewed: boolean;
  dirty?: boolean; dirtyFiles?: number; checkout?: unknown; runnerId: string; runnerName: string;
  /** The files that changed since the graph before this one, each with the task whose recorded commit touched it. */
  changes?: { path: string; change: string; task?: string; note?: string; route?: string }[];
  /** The tasks of the teams that explain changes, newest first. */
  work?: Omit<Work, 'changes'>[];
  /** The name of the product, when the model's own title does not fit the repository. */
  title?: string;
  /** True for a blueprint: a map planned from a specification, with no scan behind it. */
  blueprint?: boolean;
}

// ---- the computed graph ------------------------------------------------------------------------

interface Node extends ModelNode { chain: string[]; kids: string[]; corrected: boolean; files: number; allLines: number; changed: number; found: number; note: number; changeNote: string }

const dirOf = (path: string) => path.slice(0, Math.max(0, path.lastIndexOf('/')));
const commonDir = (paths: string[]): string => {
  let parts = dirOf(paths[0] ?? '').split('/');
  for (const path of paths) {
    const other = dirOf(path).split('/');
    let i = 0;
    while (i < parts.length && parts[i] === other[i]) i++;
    parts = parts.slice(0, i);
  }
  return parts.join('/');
};

// An area or a folder with more own files than the threshold shows the folders of those files instead.
function withFolders(nodes: ModelNode[]): ModelNode[] {
  const out = nodes.map((node) => ({ ...node }));
  const group = (owner: ModelNode, files: ModelNode[], base: string) => {
    const nested = new Map<string, ModelNode[]>();
    for (const file of files) {
      const rest = file.path!.slice(base ? base.length + 1 : 0);
      const cut = rest.indexOf('/');
      if (cut < 0) continue;
      const dir = (base ? base + '/' : '') + rest.slice(0, cut);
      nested.set(dir, [...(nested.get(dir) ?? []), file]);
    }
    for (const [dir, inside] of nested) {
      const folder: ModelNode = {
        id: 'd:' + dir, kind: Kind.FOLDER, parent: owner.id, label: dir.split('/').at(-1)!, path: dir,
        summary: `The ${inside.length} files of ${dir}.`, describedBy: 'scan',
      };
      out.push(folder);
      for (const file of inside) file.parent = folder.id;
      if (inside.length > FOLDER_THRESHOLD) group(folder, inside, dir);
    }
  };
  for (const owner of out.filter((node) => node.kind === Kind.AREA)) {
    const files = out.filter((node) => node.parent === owner.id && node.kind === Kind.FILE && node.path);
    if (files.length > FOLDER_THRESHOLD) group(owner, files, commonDir(files.map((file) => file.path!)));
  }
  return out;
}

// The kinds of connection, the most telling first, and the words for one and for several of each.
const KIND_RANK: LinkKind[] = [LinkKind.HTTP, LinkKind.RPC, LinkKind.MESSAGE, LinkKind.QUEUE, LinkKind.STORE_WRITE, LinkKind.STORE_READ, LinkKind.EXTERNAL, LinkKind.CALL, LinkKind.IMPORT, LinkKind.OTHER];
const KIND_WORDS: Partial<Record<LinkKind, [string, string]>> = {
  [LinkKind.IMPORT]: ['import', 'imports'], [LinkKind.CALL]: ['call', 'calls'], [LinkKind.HTTP]: ['web request', 'web requests'],
  [LinkKind.RPC]: ['remote call', 'remote calls'], [LinkKind.MESSAGE]: ['message', 'messages'], [LinkKind.STORE_READ]: ['read', 'reads'],
  [LinkKind.STORE_WRITE]: ['write', 'writes'], [LinkKind.QUEUE]: ['queue use', 'queue uses'], [LinkKind.EXTERNAL]: ['use', 'uses'],
  [LinkKind.OTHER]: ['connection', 'connections'],
};
const basisOf = (parts: LinkPart[]): Basis => {
  const observed = parts.some((part) => part.observed > 0), inferred = parts.some((part) => part.inferred > 0);
  return observed && inferred ? Basis.MIXED : inferred ? Basis.INFERRED : observed ? Basis.OBSERVED : Basis.UNSPECIFIED;
};
const CATEGORY: Partial<Record<Status, string>> = {
  [Status.TEST]: 'test', [Status.GENERATED]: 'generated', [Status.VENDORED]: 'vendored', [Status.DOCUMENTATION]: 'documentation', [Status.TOOLING]: 'configuration',
};

/** Builds the reader of one graph from a model, the place it belongs to, and the corrections of the person. */
export function buildGraph(model: GraphModel, meta: GraphMeta, corrections: Correction[] = []): GraphReader {
  const nodes = new Map<string, Node>();
  // A store and an external are satellites, as on the real server: they hang on the system, they are never among
  // the cards of a board, and they appear beside a board as something that its cards use.
  for (const node of withFolders(model.nodes)) nodes.set(node.id, { ...node, ...(isSatellite(node) && { parent: ROOT }), chain: [], kids: [], corrected: false, files: 0, allLines: 0, changed: 0, found: 0, note: -1, changeNote: '' });
  const title = meta.title ?? model.title;
  nodes.get(ROOT)!.label = title;
  let edges: ModelEdge[] = model.edges.filter((edge) => nodes.has(edge.from) && nodes.has(edge.to));
  const notes = new Map<string, string[]>();
  const inside = (id: string, ancestor: string): boolean => {
    for (let at = nodes.get(id); at; at = nodes.get(at.parent)) if (at.id === ancestor) return true;
    return false;
  };

  // ---- the corrections of the person. One whose item is gone is kept and not applied. ----
  const applied: Correction[] = corrections.map((correction) => {
    const item = nodes.get(correction.itemId), to = nodes.get(correction.toItemId);
    let ok = !!item;
    if (item) switch (correction.kind) {
      case CorrectionKind.RENAME: item.label = correction.text; item.describedBy = 'person'; break;
      case CorrectionKind.DESCRIBE: item.summary = correction.text; item.describedBy = 'person'; break;
      case CorrectionKind.STATUS: item.status = correction.status; break;
      case CorrectionKind.NOTE: notes.set(item.id, [...(notes.get(item.id) ?? []), correction.text]); break;
      case CorrectionKind.MOVE:
        ok = !!to && item.id !== ROOT && !inside(to.id, item.id);
        if (ok) item.parent = to!.id;
        break;
      case CorrectionKind.ADD_LINK:
        ok = !!to;
        if (ok) edges.push({ from: item.id, to: to!.id, kind: correction.linkKind || LinkKind.OTHER, inferred: true, statedBy: 'person', reason: correction.text });
        break;
      case CorrectionKind.HIDE_LINK:
        ok = !!to;
        if (ok) edges = edges.filter((edge) => !(inside(edge.from, item.id) && inside(edge.to, to!.id)));
        break;
      // A dismissal is applied below, once the findings are known. The mock keeps the finding's id as its key.
      case CorrectionKind.DISMISS: ok = model.findings.some((finding) => finding.id === correction.text && finding.items.includes(item.id)); break;
      // A saved flow is drawn below, once the steps can be built. It needs two steps whose items exist.
      case CorrectionKind.SAVE_FLOW: ok = (correction.steps ?? []).filter((step) => nodes.has(step.itemId)).length >= 2; break;
      default: ok = false;
    }
    if (ok && item && ![CorrectionKind.HIDE_LINK, CorrectionKind.DISMISS, CorrectionKind.SAVE_FLOW].includes(correction.kind)) item.corrected = true;
    // The sample has no history of what an item offered, so a rename, a description or a note of an item that the sample
    // marks as changed stands for one written before the change.
    const needsReview = ok && !!item?.outdated && [CorrectionKind.RENAME, CorrectionKind.DESCRIBE, CorrectionKind.NOTE].includes(correction.kind);
    return { ...correction, applied: ok, needsReview };
  });

  // ---- the tree: children in the order of the model, and the path from each item up to the system ----
  for (const node of nodes.values()) if (node.parent && !isSatellite(node)) nodes.get(node.parent)?.kids.push(node.id);
  for (const node of nodes.values()) {
    for (let at: Node | undefined = node; at; at = nodes.get(at.parent)) node.chain.push(at.id);
  }
  const inherited = <K extends 'process' | 'status'>(node: Node, key: K): Node[K] | undefined => {
    for (const id of node.chain) { const value = nodes.get(id)![key]; if (value) return value; }
    return undefined;
  };
  const processOf = (node: Node): string => inherited(node, 'process') ?? '';
  // A card and a step of a flow name their process by its label. The label is empty when the process is unknown or shared.
  const processLabel = (node: Node): string => { const id = processOf(node); return id ? model.processes.find((process) => process.id === id)?.label ?? id : ''; };
  const statusOf = (node: Node): Status => inherited(node, 'status') ?? Status.SHIPPED;
  // A change belongs to a task only when the task is named, as the server links it through the task's own commits.
  // An uncommitted change has no commit, so it never belongs to a task.
  const work = meta.work ?? [];
  const taskOf = (change: { change: string; task?: string }): number => change.change === 'uncommitted' ? -1 : work.findIndex((w) => w.taskId === change.task);
  const changes = (meta.changes ?? []).filter((change) => !change.route || (nodes.has(change.route) && taskOf(change) >= 0)).map((change): Change => {
    if (change.route) {
      // A changed route is listed with the file of its card and carries its own note, or none.
      const route = nodes.get(change.route)!;
      const task = taskOf(change);
      route.changeNote = change.note ?? '';
      route.note = task;
      return { itemId: route.id, path: route.path ?? '', change: 'changed', areaId: route.chain.find((id) => nodes.get(id)!.kind === Kind.AREA) ?? '',
        taskId: work[task]!.taskId, note: route.changeNote, route: route.label };
    }
    const file = nodes.get('f:' + change.path);
    const area = file?.chain.find((id) => nodes.get(id)!.kind === Kind.AREA) ?? '';
    const task = taskOf(change);
    // Only a card that changed through a task carries a note, the one that the agent wrote for it. No other sentence takes its place.
    const note = task >= 0 && file ? change.note ?? '' : '';
    if (file && note) file.changeNote = note;
    return { itemId: file?.id ?? '', path: change.path, change: change.change, areaId: area, taskId: task >= 0 ? work[task]!.taskId : '', note, route: '' };
  });
  // Each item names the newest task that changed a file inside it. The work comes newest first.
  for (const change of changes) {
    const task = work.findIndex((w) => w.taskId === change.taskId);
    if (task < 0 || change.route) continue;
    for (const id of nodes.get(change.itemId || change.areaId)?.chain ?? []) {
      const node = nodes.get(id)!;
      if (node.note < 0 || task < node.note) node.note = task;
    }
  }
  const recentWork: Work[] = work.map((w) => ({ ...w, changes: changes.filter((c) => c.taskId === w.taskId && !c.route).length })).filter((w) => w.changes > 0).slice(0, 50);
  const findings = model.findings.map((finding): Finding => ({
    id: finding.id, kind: finding.kind, severity: finding.severity, title: finding.title, detail: finding.detail,
    itemIds: finding.items.filter((id) => nodes.has(id)),
    evidence: (finding.evidence ?? []).map((e) => ({ path: e.path, line: e.line ?? 0, endLine: 0, revision: meta.revision, note: e.note ?? '' })),
    ...((dismissal) => ({ dismissed: !!dismissal, dismissalId: dismissal?.id ?? '' }))(applied.find((c) => c.applied && c.kind === CorrectionKind.DISMISS && c.text === finding.id)),
  }));
  for (const node of nodes.values()) {
    if (node.kind !== Kind.FILE) continue;
    for (const id of node.chain) { const up = nodes.get(id)!; up.files++; up.allLines += node.lines ?? 0; }
  }
  // A changed route counts on its own card only: its file already counts on the cards around it.
  for (const change of changes) for (const id of change.route ? [change.itemId] : nodes.get(change.itemId)?.chain ?? []) nodes.get(id)!.changed++;
  for (const finding of findings) {
    if (finding.dismissed) continue;
    const touched = new Set(finding.itemIds.flatMap((id) => nodes.get(id)!.chain));
    for (const id of touched) nodes.get(id)!.found++;
  }
  // What each health check read, in the order of the server's checks, and the findings that it raised.
  const every = [...nodes.values()];
  const files = every.filter((node) => node.kind === Kind.FILE).length;
  const ofKind = (...kinds: LinkKind[]) => edges.filter((edge) => kinds.includes(edge.kind) && !edge.inferred).length;
  const checks = ([
    ['cycle', 'connections', ofKind(LinkKind.IMPORT, LinkKind.CALL)], ['legacy_import', 'connections', ofKind(LinkKind.IMPORT, LinkKind.CALL)],
    ['test_imported_by_product', 'connections', ofKind(LinkKind.IMPORT, LinkKind.CALL)], ['unresolved_import', 'imports', ofKind(LinkKind.IMPORT)],
    ['unanswered_call', 'calls', ofKind(LinkKind.HTTP, LinkKind.RPC)], ['uncalled_endpoint', 'endpoints', every.filter((node) => node.kind === Kind.ENDPOINT).length],
    ['large_file', 'files', files], ['unused_file', 'files', files], ['private_file', 'files', files], ['unmapped_share', 'files', files],
  ] as const).map(([kind, unit, checked]) => ({ kind, unit, checked, found: findings.filter((finding) => finding.kind === kind && !finding.dismissed).length }));

  const card = (node: Node): Card => ({
    id: node.id, kind: node.kind, label: node.label, summary: node.summary, path: node.path ?? '', areaKind: node.areaKind ?? AreaKind.UNSPECIFIED,
    status: statusOf(node), method: node.method ?? '', address: node.address ?? '', language: node.language ?? '', children: node.kids.length,
    files: node.files, lines: node.kind === Kind.FILE ? node.lines ?? 0 : node.allLines, entryPoint: !!node.entry, changed: node.changed,
    findings: node.found, corrected: node.corrected, detailKind: node.detailKind ?? '', line: node.line ?? 0, process: processLabel(node), technical: node.technical ?? '',
    planned: !!meta.blueprint,
    changeNote: node.changeNote, changeTaskId: node.note >= 0 ? work[node.note]!.taskId : '',
    service: !!node.service,
  });
  const crumbs = (node: Node): Crumb[] => [...node.chain].reverse().map((id) => { const at = nodes.get(id)!; return { id, label: at.label, kind: at.kind }; });
  const fileOf = (node: Node): Node | undefined => node.chain.map((id) => nodes.get(id)!).find((at) => at.kind === Kind.FILE);
  const evidenceOf = (edge: ModelEdge): Evidence[] => {
    if (edge.inferred) return [];
    const path = edge.path ?? fileOf(nodes.get(edge.from)!)?.path ?? '';
    return path ? [{ path, line: edge.line ?? 0, endLine: 0, revision: meta.revision, note: edge.note ?? edge.label ?? '' }] : [];
  };
  const crosses = (edge: ModelEdge): boolean => {
    const a = processOf(nodes.get(edge.from)!), b = processOf(nodes.get(edge.to)!);
    return !!a && !!b && a !== b;
  };

  // The card that stands for an item on the board of a focus. Inside the focus it is the child of the focus that
  // holds the item, and the focus stands for itself. Outside, it depends on the focus, as on the real server:
  // around a system, an area, a folder or a file it is the child of their nearest shared ancestor, so that near
  // things stay detailed and the picture stays small. Around an address, a store or an external it is the file of
  // the other end, and around a definition it is the other end itself.
  const standIn = (id: string, focus: Node): { id: string; inside: boolean } | undefined => {
    const node = nodes.get(id)!;
    const chain = node.chain;
    const at = chain.indexOf(focus.id);
    if (at === 0) return { id: focus.id, inside: true };
    if (isSatellite(node)) return { id, inside: false };
    if (at > 0) return { id: chain[at - 1]!, inside: true };
    if (focus.kind === Kind.SYMBOL) return { id, inside: false };
    if (focus.kind === Kind.ENDPOINT || focus.kind === Kind.STORE || focus.kind === Kind.EXTERNAL) return { id: fileOf(node)?.id ?? id, inside: false };
    const shared = chain.findIndex((up) => focus.chain.includes(up));
    return shared > 0 ? { id: chain[shared - 1]!, inside: false } : undefined;
  };

  interface Gathered { from: string; to: string; edges: ModelEdge[] }
  const gather = (list: Gathered[]): Link[] => list.map(({ from, to, edges: single }) => {
    const parts = new Map<LinkKind, LinkPart>();
    for (const edge of single) {
      const part = parts.get(edge.kind) ?? { kind: edge.kind, observed: 0, inferred: 0 };
      if (edge.inferred) part.inferred++; else part.observed++;
      parts.set(edge.kind, part);
    }
    const list = [...parts.values()].sort((a, b) => KIND_RANK.indexOf(a.kind) - KIND_RANK.indexOf(b.kind));
    // The short label of an arrow: what a single connection carries, or the count of the most telling kind.
    const first = single[0]!, top = list[0]!;
    const label = single.length === 1 ? first.label ?? (first.inferred ? '' : nodes.get(first.to)!.label)
      : parts.has(LinkKind.STORE_READ) && parts.has(LinkKind.STORE_WRITE) ? 'reads and writes'
      : `${top.observed + top.inferred} ${KIND_WORDS[top.kind]![top.observed + top.inferred === 1 ? 0 : 1]}`;
    return { from, to, parts: list, basis: basisOf(list), label, crossesProcess: single.some(crosses), connections: single.length };
  });
  // Every link between the stand-ins of one focus, with the stand-ins that lie outside it.
  const surroundings = (focus: Node, hiddenKinds: LinkKind[], hiddenStatuses: Status[]) => {
    const hidden = (id: string) => hiddenStatuses.includes(statusOf(nodes.get(id)!));
    const links = new Map<string, Gathered & { fromInside: boolean; toInside: boolean }>();
    for (const edge of edges) {
      if (hiddenKinds.includes(edge.kind) || hidden(edge.from) || hidden(edge.to)) continue;
      const a = standIn(edge.from, focus), b = standIn(edge.to, focus);
      if (!a || !b || a.id === b.id || (!a.inside && !b.inside)) continue;
      const key = a.id + '\n' + b.id;
      const link = links.get(key) ?? { from: a.id, to: b.id, edges: [], fromInside: a.inside, toInside: b.inside };
      link.edges.push(edge);
      links.set(key, link);
    }
    return [...links.values()];
  };
  // The cards outside a board, counted by their connections with the cards that the board draws. An outside card
  // is on one side only: among what the board uses when the board uses it at least as much as it uses the board.
  const sides = (links: ReturnType<typeof surroundings>, drawn: Set<string>) => {
    const count = new Map<string, { out: number; in: number }>();
    for (const link of links) {
      if (link.fromInside === link.toInside || !drawn.has(link.fromInside ? link.from : link.to)) continue;
      const outside = link.fromInside ? link.to : link.from;
      const side = count.get(outside) ?? { out: 0, in: 0 };
      if (link.fromInside) side.out += link.edges.length; else side.in += link.edges.length;
      count.set(outside, side);
    }
    const order = [...nodes.keys()];
    const strongest = (uses: boolean) => [...count].filter(([, side]) => (side.out >= side.in) === uses)
      .sort((x, y) => y[1].out + y[1].in - (x[1].out + x[1].in) || order.indexOf(x[0]) - order.indexOf(y[0])).map(([id]) => id);
    return { usedBy: strongest(false), uses: strongest(true) };
  };

  const stepsOf = (items: { item: string; note: string }[]): FlowStep[] => {
    const steps: FlowStep[] = [];
    let lastProcess = '';
    items.forEach(({ item, note }, at) => {
      const node = nodes.get(item);
      if (!node) return;
      // The connection that reaches the step: from the step before it, or from the nearest earlier step that has one.
      let edge: ModelEdge | undefined;
      for (let back = at - 1; back >= 0 && !edge; back--) {
        const from = items[back]!.item;
        edge = edges.find((e) => inside(e.from, from) && inside(e.to, item)) ?? (back === at - 1 ? edges.find((e) => inside(e.from, item) && inside(e.to, from) && isStore(nodes.get(from)!)) : undefined);
      }
      const process = processOf(node);
      steps.push({
        itemId: item, note, label: node.label, process: processLabel(node),
        basis: edge ? (edge.inferred ? Basis.INFERRED : Basis.OBSERVED) : Basis.UNSPECIFIED, linkKind: edge?.kind ?? LinkKind.UNSPECIFIED,
        crossesProcess: !!process && !!lastProcess && process !== lastProcess, evidence: edge ? evidenceOf(edge) : [],
      });
      if (process) lastProcess = process;
    });
    return steps;
  };
  const isStore = (node: Node) => node.kind === Kind.STORE;
  // The person's edits of the steps of a flow. A step that shows another item is drawn again with the steps after it,
  // so that each says how it is reached. An edit whose step is gone stays listed and is not applied.
  const editFlow = (flow: Flow): Flow => {
    for (const c of applied) {
      if (c.kind !== CorrectionKind.EDIT_FLOW_STEP || c.flowId !== flow.id) continue;
      const to = c.toItemId || c.itemId;
      const at = stepAt(flow.steps.map((step) => step.itemId), c.step ?? 0, c.itemId);
      if (at < 0 || !nodes.has(to) || to === ROOT) continue;
      if (to === c.itemId) flow.steps[at]!.note = c.text;
      else {
        const marks = flow.steps.map((step) => step.correctionId);
        flow.steps = stepsOf(flow.steps.map((step, i) => (i === at ? { item: to, note: c.text } : { item: step.itemId, note: step.note })));
        flow.steps.forEach((step, i) => { if (marks[i]) step.correctionId = marks[i]; });
      }
      flow.steps[at]!.correctionId = c.id;
      c.applied = true;
    }
    return flow;
  };
  const flows = model.flows.map((flow): Flow => editFlow({ id: flow.id, title: flow.title, description: flow.description, origin: flow.origin, steps: stepsOf(flow.steps) }));
  // The flows that the person saved follow those of the plan. A step whose item is gone is left out and counted.
  for (const c of applied) {
    if (!c.applied || c.kind !== CorrectionKind.SAVE_FLOW) continue;
    const saved = c.steps ?? [];
    const steps = stepsOf(saved.map((step) => ({ item: step.itemId, note: step.note })));
    flows.push({ id: `saved:${c.id}`, title: c.text, description: '', origin: 'person', steps, correctionId: c.id, droppedSteps: saved.length - steps.length });
  }

  // The walkthrough of a screen, as the server draws it: the screen, its first request, the code that
  // answers it, and the data or outside service where the request ends.
  const walkTo = (start: string, kinds: LinkKind[]): string[] | undefined => {
    const came = new Map<string, string>([[start, '']]);
    const queue = [start];
    for (let head = 0; head < queue.length && head < 400; head++) {
      const id = queue[head]!;
      for (const edge of edges) {
        if (!inside(edge.from, id) || came.has(edge.to)) continue;
        came.set(edge.to, id);
        if (kinds.includes(edge.kind)) {
          const found: string[] = [];
          for (let at = edge.to; at; at = came.get(at)!) found.unshift(at);
          return found;
        }
        queue.push(edge.to);
      }
    }
    return undefined;
  };
  const screenWalk = (item: string, label: string): Flow | undefined => {
    const request = walkTo(item, [LinkKind.HTTP, LinkKind.RPC, LinkKind.MESSAGE]);
    const chain = request ?? [item];
    const end = walkTo(chain.at(-1)!, [LinkKind.STORE_WRITE, LinkKind.STORE_READ, LinkKind.QUEUE, LinkKind.EXTERNAL]);
    const ids = end ? [...chain, ...end.slice(1)] : chain;
    if (ids.length < 2) return undefined;
    const what = request && end ? 'the first request that it makes, the code that answers it, and where the request ends.'
      : request ? 'the first request that it makes and the code that answers it. The scan found no data or outside service behind that code.'
        : 'the data or outside service that it uses. The scan found no request that it makes.';
    return editFlow({
      id: `screen:${item}`, title: `Behind ${label}`, origin: 'screen', description: `What lies behind ${label}: ${what}`,
      steps: stepsOf(ids.map((id) => ({ item: id, note: nodes.get(id)?.summary ?? '' }))),
    });
  };
  // Everything behind a screen, as on the server: first every request, call, handler and store that its own code
  // reaches, then each component that it imports with what that component reaches in turn. An import is followed only out
  // of the screen itself, so that a shared library of components does not crowd out the requests.
  const behindOf = (item: string): string[] => {
    const seen = new Set([item]);
    const out: string[] = [];
    const walk = (from: string) => {
      const queue = [from];
      for (let head = 0; head < queue.length && out.length < 40; head++) {
        for (const edge of edges) {
          if (out.length >= 40) break;
          if (edge.kind === LinkKind.IMPORT || !inside(edge.from, queue[head]!) || seen.has(edge.to)) continue;
          seen.add(edge.to); out.push(edge.to); queue.push(edge.to);
        }
      }
    };
    walk(item);
    for (const edge of edges) {
      if (out.length >= 40) break;
      if (edge.kind !== LinkKind.IMPORT || !inside(edge.from, item) || seen.has(edge.to)) continue;
      seen.add(edge.to); out.push(edge.to); walk(edge.to);
    }
    return out;
  };

  // The screens and the tour are made once, so that the edits of the person count among the applied corrections.
  const screens = model.screens.filter((screen) => nodes.has(screen.item)).map((screen) => {
    const node = nodes.get(screen.item)!;
    return { itemId: node.id, route: screen.route, label: node.label, path: node.path ?? '', walkthrough: screenWalk(node.id, node.label), behind: behindOf(node.id) };
  });
  const tour: TourStop[] = model.tour.filter((stop) => nodes.has(stop.item)).map((stop) => ({ itemId: stop.item, title: stop.title, note: stop.note }));
  for (const c of applied) {
    if (c.kind !== CorrectionKind.EDIT_TOUR_STOP) continue;
    const at = stepAt(tour.map((stop) => stop.itemId), c.step ?? 0, c.itemId);
    if (at < 0) continue;
    tour[at] = { ...tour[at]!, title: c.title || tour[at]!.title, note: c.text, correctionId: c.id };
    c.applied = true;
  }

  const all = [...nodes.values()];
  const count = (kind: Kind) => all.filter((node) => node.kind === kind).length;
  const fileNodes = all.filter((node) => node.kind === Kind.FILE);
  const categories = new Map<string, { category: string; files: number; lines: number; mapped: boolean }>();
  for (const file of fileNodes) {
    const category = CATEGORY[statusOf(file)] ?? 'code';
    const row = categories.get(category) ?? { category, files: 0, lines: 0, mapped: true };
    row.files++; row.lines += file.lines ?? 0;
    categories.set(category, row);
  }
  const unmappedFiles = model.unmapped.reduce((sum, row) => sum + row.files, 0);
  const info: GraphInfo = {
    id: meta.id, repositoryId: meta.repositoryId, revision: meta.revision, branch: model.branch, dirty: !!meta.dirty, dirtyFiles: meta.dirtyFiles ?? 0,
    createdAt: timestampFromMs(meta.createdAt), jobId: meta.jobId, agentReviewed: meta.agentReviewed, title, summary: model.summary,
    counts: {
      areas: count(Kind.AREA), files: fileNodes.length, lines: nodes.get(ROOT)!.allLines, symbols: count(Kind.SYMBOL), endpoints: count(Kind.ENDPOINT),
      stores: count(Kind.STORE), externals: count(Kind.EXTERNAL), screens: model.screens.length, flows: flows.length, findings: findings.filter((one) => !one.dismissed).length,
      observedConnections: edges.filter((edge) => !edge.inferred).length, inferredConnections: edges.filter((edge) => edge.inferred).length,
      processConnections: edges.filter(crosses).length,
    },
    coverage: {
      filesTracked: fileNodes.length + unmappedFiles + model.unassigned, filesMapped: fileNodes.length, filesUnassigned: model.unassigned,
      categories: [...categories.values(), ...model.unmapped.map((row) => ({ ...row, mapped: false }))], gaps: model.gaps, partial: !!model.partial,
      // The coverage rule of the server counts the files of product code: the drawn files and the unassigned ones.
      codeFiles: fileNodes.length + model.unassigned, codeMapped: fileNodes.length, codeUnassigned: model.unassigned, codeExcluded: 0,
      unassignedFolders: unassignedFolders(model),
    },
    checkout: meta.checkout, runnerId: meta.runnerId, runnerName: meta.runnerName, rootId: ROOT, corrections: applied.filter((c) => c.applied).length,
    blueprint: !!meta.blueprint,
  };

  const neighbors = (node: Node) => {
    // An item without a board of its own, such as a symbol, has connections on itself.
    const own = { in: new Map<string, ModelEdge[]>(), out: new Map<string, ModelEdge[]>() };
    for (const edge of edges) {
      const from = inside(edge.from, node.id), to = inside(edge.to, node.id);
      if (from === to) continue;
      const other = standIn(from ? edge.to : edge.from, node);
      if (!other || other.inside) continue;
      const side = from ? own.out : own.in;
      side.set(other.id, [...(side.get(other.id) ?? []), edge]);
    }
    const list =(side: Map<string, ModelEdge[]>): Neighbor[] => [...side].sort((x, y) => y[1].length - x[1].length).map(([id, single]) => {
      const link = gather([{ from: node.id, to: id, edges: single }])[0]!;
      return { card: card(nodes.get(id)!), parts: link.parts, basis: link.basis, crossesProcess: link.crossesProcess };
    });
    return { usedBy: list(own.in), uses: list(own.out) };
  };

  // The card of the system view that holds an item: the child of the system on its chain.
  const topCard = (node: Node): string => node.chain.at(-2) ?? node.id;
  const reader: GraphReader = {
    info: () => info,
    files: () => fileNodes.length,
    systemFacts: () => ({
      requests: (model.requests ?? []).flatMap((request) => {
        const from = nodes.get(request.from);
        return from ? [{ method: request.method, address: request.address, path: from.path ?? '', line: request.line, card: topCard(from), process: processLabel(from) }] : [];
      }),
      endpoints: all.filter((node) => node.kind === Kind.ENDPOINT && node.method && node.address)
        .map((node) => ({ item: node.id, card: topCard(node), label: node.label, method: node.method!, address: node.address!, process: processLabel(node) })),
      calls: (model.procedureCalls ?? []).flatMap((call) => {
        const from = nodes.get(call.from);
        return from ? [{ procedure: call.procedure, address: call.address, path: from.path ?? '', line: call.line, card: topCard(from), process: processLabel(from) }] : [];
      }),
      handlers: all.filter((node) => node.kind === Kind.ENDPOINT && node.procedure)
        .map((node) => ({ procedure: node.procedure!, item: node.id, card: topCard(node), label: node.label, process: processLabel(node) })),
    }),
    has: (itemId) => nodes.has(itemId),
    summary: () => ({
      info,
      tour,
      flows,
      entryPoints: model.entryPoints.filter((entry) => nodes.has(entry.item)).map((entry) => {
        const node = nodes.get(entry.item)!;
        return { itemId: node.id, kind: entry.kind, label: node.label, path: node.path ?? '', line: node.line ?? 0 };
      }),
      screens,
      findings, recentChanges: changes.slice(0, 200), recentWork, corrections: applied,
      processes: model.processes, checks,
    }),
    board(itemId, page, hiddenKinds, hiddenStatuses) {
      const focus = nodes.get(itemId || ROOT);
      if (!focus) return undefined;
      // Meaningful entry points come first. The sort keeps the order of the model otherwise.
      const kids = focus.kids.map((id) => nodes.get(id)!).filter((kid) => !hiddenStatuses.includes(statusOf(kid)))
        .sort((a, b) => Number(!!b.entry) - Number(!!a.entry));
      const pages = Math.max(1, Math.ceil(kids.length / MAX_BOARD_CARDS));
      const at = Math.min(Math.max(0, page), pages - 1);
      const shown = kids.slice(at * MAX_BOARD_CARDS, (at + 1) * MAX_BOARD_CARDS);
      const links = surroundings(focus, hiddenKinds, hiddenStatuses);
      // A connection of the focus itself, such as the import of a file without definitions, ends at the focus.
      const cards = new Set([focus.id, ...shown.map((kid) => kid.id)]);
      const around = sides(links, cards);
      const usedBy = around.usedBy.slice(0, MAX_OUTSIDE_CARDS), uses = around.uses.slice(0, MAX_OUTSIDE_CARDS);
      const drawn = new Set([...cards, ...usedBy, ...uses]);
      return {
        graphId: meta.id, focus: card(focus), breadcrumbs: crumbs(focus), cards: shown.map(card),
        usedBy: usedBy.map((id) => card(nodes.get(id)!)), uses: uses.map((id) => card(nodes.get(id)!)),
        links: gather(links.filter((link) => drawn.has(link.from) && drawn.has(link.to))),
        moreCards: kids.length - shown.length, moreUsedBy: around.usedBy.length - usedBy.length, moreUses: around.uses.length - uses.length,
        page: at, pages,
      };
    },
    focusedBoard(itemIds, hiddenKinds, hiddenStatuses) {
      const given = [...new Set(itemIds)].filter((id) => id !== ROOT && nodes.has(id)).slice(0, MAX_FOCUSED_CARDS);
      if (!given.length) return undefined;
      const set = new Set(given);
      // A connection counts for the deepest given item that holds each of its ends.
      const holder = (id: string): string | undefined => {
        for (let at: string | undefined = id; at; at = nodes.get(at)?.parent || undefined) if (set.has(at)) return at;
        return undefined;
      };
      const hidden = (id: string) => hiddenStatuses.includes(statusOf(nodes.get(id)!));
      const links = new Map<string, Gathered>();
      for (const edge of edges) {
        if (hiddenKinds.includes(edge.kind) || hidden(edge.from) || hidden(edge.to)) continue;
        const a = holder(edge.from), b = holder(edge.to);
        if (!a || !b || a === b) continue;
        const key = a + '\n' + b;
        const link = links.get(key) ?? { from: a, to: b, edges: [] };
        link.edges.push(edge);
        links.set(key, link);
      }
      const root = nodes.get(ROOT)!;
      return {
        graphId: meta.id, focus: card(root), breadcrumbs: crumbs(root), cards: given.map((id) => card(nodes.get(id)!)),
        usedBy: [], uses: [], links: gather([...links.values()]), moreCards: 0, moreUsedBy: 0, moreUses: 0, page: 0, pages: 1,
      };
    },
    item(itemId) {
      const node = nodes.get(itemId);
      if (!node) return undefined;
      const { usedBy, uses } = neighbors(node);
      const within = all.filter((other) => other.chain.includes(node.id));
      const file = fileOf(node);
      const evidence: Evidence[] = node.path && node.kind !== Kind.AREA && node.kind !== Kind.FOLDER
        ? [{ path: node.path, line: node.line ?? 0, endLine: node.endLine ?? 0, revision: meta.revision, note: node.kind === Kind.FILE ? 'The file.' : `Where ${node.label} is defined.` }]
        : within.filter((other) => other.entry && other.path).slice(0, 5).map((other) => ({ path: other.path!, line: other.line ?? 0, endLine: 0, revision: meta.revision, note: `${other.label} starts here.` }));
      return {
        card: card(node), details: node.details ?? '', breadcrumbs: crumbs(node), evidence,
        usedBy: usedBy.slice(0, MAX_NEIGHBORS), uses: uses.slice(0, MAX_NEIGHBORS), usedByTotal: usedBy.length, usesTotal: uses.length,
        endpoints: within.filter((other) => other.kind === Kind.ENDPOINT && other.id !== node.id).slice(0, 60).map(card),
        symbols: node.kind === Kind.FILE ? within.filter((other) => other.kind === Kind.SYMBOL).slice(0, 60).map(card) : [],
        findings: findings.filter((finding) => finding.itemIds.some((id) => inside(id, node.id))),
        corrections: applied.filter((correction) => correction.itemId === node.id || correction.toItemId === node.id),
        notes: [...(node.notes ?? []), ...(notes.get(node.id) ?? [])],
        openPath: node.path && node.kind !== Kind.FOLDER && node.kind !== Kind.AREA ? node.path : file?.path ?? '',
        openLine: node.kind === Kind.FILE ? 0 : node.line ?? 0,
        flowIds: flows.filter((flow) => flow.steps.some((step) => inside(step.itemId, node.id))).map((flow) => flow.id),
        describedBy: node.describedBy ?? (meta.agentReviewed && node.kind === Kind.AREA ? 'agent' : 'scan'),
        // The words of a person never go out of date.
        descriptionOutdated: !!node.outdated && node.describedBy !== 'person',
      };
    },
    connection(from, to, page) {
      const a = nodes.get(from), b = nodes.get(to);
      if (!a || !b) return undefined;
      const single = edges.filter((edge) => inside(edge.from, a.id) && inside(edge.to, b.id));
      const at = Math.max(0, page);
      return {
        total: single.length, from: card(a), to: card(b),
        connections: single.slice(at * CONNECTION_PAGE, (at + 1) * CONNECTION_PAGE).map((edge) => ({
          from: card(nodes.get(edge.from)!), to: card(nodes.get(edge.to)!), kind: edge.kind, basis: edge.inferred ? Basis.INFERRED : Basis.OBSERVED,
          label: edge.label ?? '', evidence: evidenceOf(edge), statedBy: edge.inferred ? edge.statedBy ?? 'agent' : '', reason: edge.inferred ? edge.reason ?? '' : '',
          crossesProcess: crosses(edge),
        })),
      };
    },
    components(board, paths) {
      return componentPlacements(board, paths, all.filter((node) => node.kind === Kind.FILE && node.path)
        .map((node) => ({ path: node.path!, chain: crumbs(node).reverse() })));
    },
    search(query, kinds) {
      const words = query.toLowerCase().split(/\s+/).filter(Boolean);
      if (!words.length) return { hits: [], total: 0 };
      const scored: { node: Node; score: number }[] = [];
      for (const node of all) {
        if (node.id === ROOT || (kinds.length && !kinds.includes(node.kind))) continue;
        const label = node.label.toLowerCase(), where = `${node.path ?? ''} ${node.address ?? ''} ${node.method ?? ''}`.toLowerCase(), text = node.summary.toLowerCase();
        let score = 0;
        for (const word of words) {
          const one = label === word ? 8 : label.startsWith(word) ? 6 : label.includes(word) ? 4 : where.includes(word) ? 2 : text.includes(word) ? 1 : 0;
          if (!one) { score = 0; break; }
          score += one;
        }
        if (score) scored.push({ node, score: score + (node.kind === Kind.AREA ? 0.5 : 0) });
      }
      scored.sort((x, y) => y.score - x.score || x.node.label.localeCompare(y.node.label));
      return {
        total: scored.length,
        hits: scored.slice(0, MAX_HITS).map(({ node }) => ({ card: card(node), boardId: node.parent || ROOT, breadcrumbs: crumbs(nodes.get(node.parent) ?? node) })),
      };
    },
    path(from, to) {
      const a = nodes.get(from), b = nodes.get(to);
      if (!a || !b || a.id === b.id) return undefined;
      const walk = (start: Node, goal: Node): string[] | undefined => {
        const came = new Map<string, string>();
        const queue = all.filter((node) => node.chain.includes(start.id)).map((node) => node.id);
        for (const id of queue) came.set(id, '');
        for (let head = 0; head < queue.length; head++) {
          const id = queue[head]!;
          if (inside(id, goal.id)) {
            const found: string[] = [];
            for (let at = id; at; at = came.get(at)!) found.unshift(at);
            return found;
          }
          for (const edge of edges) if (edge.from === id && !came.has(edge.to)) { came.set(edge.to, id); queue.push(edge.to); }
        }
        return undefined;
      };
      const forward = walk(a, b);
      const found = forward ?? walk(b, a);
      if (!found) return undefined;
      const [first, last] = forward ? [a, b] : [b, a];
      return {
        id: `trace:${first.id}:${last.id}`, title: `${first.label} to ${last.label}`, origin: 'traced',
        description: `The shortest path of connections from ${first.label} to ${last.label}.`,
        steps: stepsOf(found.map((item) => ({ item, note: nodes.get(item)!.summary }))),
      };
    },
    pageInput() {
      const summary = reader.summary() as GraphSummary & { tour: PageInput['tour']; screens: PageInput['screens'] };
      const order: Node[] = [];
      const walk = (node: Node) => { order.push(node); for (const id of node.kids) walk(nodes.get(id)!); };
      walk(nodes.get(ROOT)!);
      for (const node of nodes.values()) if (isSatellite(node)) walk(node);
      return {
        title, summary: model.summary, revision: meta.revision, createdAt: meta.createdAt,
        nodes: order.map((node) => ({
          id: node.id, kind: node.kind, parent: node.id === ROOT ? '' : node.parent, label: node.label, summary: node.summary, path: node.path, line: node.line,
          technical: node.technical, detailKind: node.detailKind, changeTaskId: node.note >= 0 ? work[node.note]!.taskId : '',
          changeNote: node.changeNote,
          method: node.method, address: node.address, status: statusOf(node), process: processLabel(node), files: node.files,
          notes: [...(node.notes ?? []), ...(notes.get(node.id) ?? [])],
        })),
        links: edges.map((edge) => ({ from: edge.from, to: edge.to, kind: edge.kind, count: 1, crosses: crosses(edge), inferred: !!edge.inferred })),
        tour: summary.tour, flows, screens: summary.screens, changes: changes.slice(0, 200), work: recentWork, findings: findings.filter((finding) => !finding.dismissed),
      };
    },
    export(format, contents) {
      const name = title.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'architecture';
      const encode = (text: string) => new TextEncoder().encode(text);
      if (format === ExportFormat.MARKDOWN) {
        const lines = [`# ${title}`, '', model.summary, '', `Revision ${meta.revision}. ${fileNodes.length} files in ${count(Kind.AREA)} areas.`, '', '## Areas', ''];
        const walk = (node: Node, depth: number) => {
          for (const kid of node.kids.map((id) => nodes.get(id)!).filter((kid) => kid.kind === Kind.AREA)) {
            lines.push(`${'  '.repeat(depth)}- **${kid.label}** (${kid.files} files): ${kid.summary}`);
            walk(kid, depth + 1);
          }
        };
        walk(nodes.get(ROOT)!, 0);
        lines.push('', '## Flows', '');
        for (const flow of flows) {
          lines.push(`### ${flow.title}`, '', flow.description, '');
          flow.steps.forEach((step, at) => lines.push(`${at + 1}. ${step.label}${step.crossesProcess ? ` (crosses into ${step.process})` : ''}: ${step.note}`));
          lines.push('');
        }
        lines.push('## Findings', '');
        for (const finding of findings) lines.push(`- ${['', 'Note', 'Warning', 'Problem'][finding.severity] ?? 'Note'}: ${finding.title}. ${finding.detail}`);
        return { fileName: `${name}-architecture.md`, mediaType: 'text/markdown; charset=utf-8', data: encode(lines.join('\n') + '\n') };
      }
      // Without the recent work, the file names no task. With it, the sentences of a task pass the rule of the real server.
      const recent = !!contents?.recentWork;
      const itemOf = (node: Node) => {
        const { changeNote, changeTaskId, ...rest } = card(node);
        const note = recent && changeTaskId ? exportSentence(changeNote) : '';
        return { ...rest, parent: node.parent, ...(recent && changeTaskId && { changeTaskId }), ...(note && { changeNote: note }) };
      };
      const document = {
        schemaVersion: 1, graph: { ...info, createdAt: new Date(meta.createdAt).toISOString() },
        items: all.map(itemOf),
        // Without the recent work, a change names no task and no note. With it, a note passes the same rule as a sentence.
        // A route that changed through a task is left out without the recent work, since only the task says it changed.
        recentChanges: changes.slice(0, 200).filter((change) => recent || !change.route)
          .map(({ taskId, note, route, ...rest }) => (recent ? { ...rest, taskId, ...(route && { route }), ...(exportSentence(note) && { note: exportSentence(note) }) } : rest)),
        recentWork: recent ? recentWork.map((w) => ({ ...w, title: exportSentence(w.title), asked: exportSentence(w.asked), done: exportSentence(w.done) })) : [],
        connections: edges.map((edge) => ({ from: edge.from, to: edge.to, kind: LinkKind[edge.kind], basis: edge.inferred ? 'INFERRED' : 'OBSERVED', label: edge.label ?? '', evidence: evidenceOf(edge) })),
        flows, findings, tour, corrections: applied.map(({ createdAt: _, ...rest }) => rest),
      };
      return { fileName: `${name}-architecture.json`, mediaType: 'application/json', data: encode(JSON.stringify(document, null, 1)) };
    },
  };
  return reader;
}

/** The folders of the unassigned files that a gap of the model names, the largest first. */
function unassignedFolders(model: GraphModel): { folder: string; files: number }[] {
  const counts = new Map<string, number>();
  for (const path of model.gaps.find((gap) => gap.kind === 'unmapped')?.paths ?? []) {
    const folder = path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '.';
    counts.set(folder, (counts.get(folder) ?? 0) + 1);
  }
  return [...counts].map(([folder, files]) => ({ folder, files })).sort((a, b) => b.files - a.files || a.folder.localeCompare(b.folder));
}
