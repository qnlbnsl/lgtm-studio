import assert from 'node:assert/strict';
import { test } from 'node:test';
import { create, toJson } from '@bufbuild/protobuf';
import { Code, ConnectError, createClient, createRouterTransport } from '@connectrpc/connect';
import { AgentService } from '@lgtm/api/agents';
import {
  ArchitectureAnalysis as Analysis, ArchitectureBasis as Basis, ArchitectureBoardSchema, ArchitectureCorrectionKind as CorrectionKind, ArchitectureExportFormat as ExportFormat,
  ArchitectureFailureKind as FailureKind, ArchitectureGraphSchema, ArchitectureItemKind as Kind, ArchitectureItemSchema, ArchitectureJobStage as Stage,
  ArchitectureJobState as JobState, ArchitectureLinkKind as LinkKind, ArchitectureReviewFindingKind as FindingKind, ArchitectureService, ArchitectureStatus as Status,
  GetArchitectureConnectionResponseSchema, type ArchitectureState,
} from '@lgtm/api/architecture';
import { ChatScope, ChatService } from '@lgtm/api/chats';
import { FileService } from '@lgtm/api/checkouts';
import { SessionService } from '@lgtm/api/session';
import { buildGraph, MAX_BOARD_CARDS, MAX_NEIGHBORS, MAX_OUTSIDE_CARDS, sym, type Correction } from '../src/architecture-graph.ts';
import { docksideModel, fieldnotesModel } from '../src/architecture-sample.ts';
import { architectureSample as sample, architectureWorkspace, sourceText } from '../src/architecture-workspace.ts';
import type { GraphFixture } from '../src/architecture-fixture.ts';

const meta = { id: 'graph-test', repositoryId: 'test', jobId: 'job', createdAt: 0, revision: 'a'.repeat(40), agentReviewed: true, clientId: 'c', clientName: 'Client' };
const graph = (corrections: Correction[] = [], changes: { path: string; change: string }[] = []) => buildGraph(docksideModel(), { ...meta, changes }, corrections);
const ids = (cards: { id: string }[]) => cards.map((card) => card.id);
const correction = (more: Partial<Correction>): Correction => ({ id: 'c1', kind: CorrectionKind.RENAME, itemId: '', toItemId: '', text: '', status: Status.UNSPECIFIED, linkKind: LinkKind.UNSPECIFIED, applied: false, ...more });
const refuses = (code: Code) => (error: unknown) => error instanceof ConnectError && error.code === code;

// ---- the boards ------------------------------------------------------------------------------

test('the system view shows the top areas and the externals, entry points first, with links between processes', () => {
  const board = graph().board('', 0, [], [])!;
  assert.equal(board.focus.id, 'sys');
  assert.deepEqual(board.breadcrumbs.map((crumb) => crumb.id), ['sys']);
  assert.deepEqual(ids(board.cards), ['a:web', 'a:server', 'a:worker', 'a:store', 'a:contract', 'a:adapters', 'a:legacy', 'a:tests', 'a:ops']);
  // A store and an external are never cards of a board. They stand beside it as what its cards use.
  assert.deepEqual(ids(board.uses).sort(), ['t:import_jobs', 't:import_rows', 't:imports', 't:products', 't:sessions', 'x:identity', 'x:mailer', 'x:objectstore']);
  assert.deepEqual([board.usedBy, board.moreCards, board.moreUses, board.page, board.pages], [[], 0, 0, 0, 1]);
  const web = board.cards[0]!;
  assert.equal(web.process, 'Website');
  assert.equal(web.entryPoint, true);
  assert.ok(web.children >= 6 && web.files > 40 && web.lines > 2000);
  const request = board.links.find((link) => link.from === 'a:web' && link.to === 'a:server')!;
  assert.deepEqual(request.parts, [{ kind: LinkKind.HTTP, observed: 9, inferred: 0 }]);
  assert.deepEqual([request.basis, request.crossesProcess, request.connections], [Basis.OBSERVED, true, 9]);
  // The server and the worker never call each other: the agent stated their connection.
  const queue = board.links.find((link) => link.from === 'a:server' && link.to === 'a:worker')!;
  assert.deepEqual([queue.basis, queue.crossesProcess, queue.label], [Basis.INFERRED, true, 'approved imports']);
  // A link to an external gathers an observed and an inferred connection apart.
  assert.equal(board.links.find((link) => link.from === 'a:server' && link.to === 'x:identity')!.basis, Basis.INFERRED);
  assert.equal(board.links.find((link) => link.from === 'a:worker' && link.to === 'x:mailer')!.basis, Basis.OBSERVED);
  // No link joins a card with itself, and every link joins two cards of the board.
  const drawn = new Set(ids([...board.cards, ...board.uses]));
  for (const link of board.links) assert.ok(link.from !== link.to && drawn.has(link.from) && drawn.has(link.to), `${link.from} to ${link.to}`);
});

test('a board inside an area shows near neighbours in detail and far ones as their top area', () => {
  const board = graph().board('a:web.api', 0, [], [])!;
  assert.deepEqual(board.breadcrumbs.map((crumb) => crumb.label), ['Dockside', 'Website', 'Calls to the server']);
  assert.deepEqual(ids(board.cards), ['f:web/src/api/client.ts', 'f:web/src/api/imports.ts', 'f:web/src/api/products.ts', 'f:web/src/api/session.ts']);
  // The screens beside it are areas of the same parent. The server is one card, however deep its addresses lie.
  assert.deepEqual(ids(board.usedBy).sort(), ['a:web.catalog', 'a:web.imports', 'a:web.lab', 'a:web.session']);
  assert.deepEqual(ids(board.uses).sort(), ['a:contract', 'a:server']);
  const out = board.links.find((link) => link.from === 'f:web/src/api/imports.ts' && link.to === 'a:server')!;
  assert.deepEqual([out.connections, out.crossesProcess], [5, true]);
  const inner = board.links.find((link) => link.from === 'f:web/src/api/imports.ts' && link.to === 'f:web/src/api/client.ts')!;
  assert.deepEqual([inner.parts, inner.label, inner.crossesProcess], [[{ kind: LinkKind.CALL, observed: 5, inferred: 0 }], '5 calls', false]);
  assert.equal(out.label, '5 web requests');
});

test('drilling goes on to a file, its symbols, and a symbol without a board of its own', () => {
  const reader = graph();
  const file = reader.board('f:web/src/api/imports.ts', 0, [], [])!;
  assert.deepEqual(file.cards.map((card) => [card.label, card.kind, card.line]), [
    ['listImports', Kind.SYMBOL, 11], ['getImport', Kind.SYMBOL, 22], ['uploadImport', Kind.SYMBOL, 33], ['approveImport', Kind.SYMBOL, 48], ['rejectImport', Kind.SYMBOL, 61]]);
  assert.deepEqual(file.breadcrumbs.map((crumb) => crumb.kind), [Kind.SYSTEM, Kind.AREA, Kind.AREA, Kind.FILE]);
  const symbol = reader.board(sym('web/src/api/imports.ts', 'approveImport'), 0, [], [])!;
  assert.equal(symbol.focus.children, 0);
  assert.deepEqual(symbol.cards, []);
  const routes = reader.board('f:server/http/routes.go', 0, [], [])!;
  assert.equal(routes.cards.filter((card) => card.kind === Kind.ENDPOINT).length, 10);
  assert.deepEqual([routes.cards[1]!.method, routes.cards[1]!.address], ['GET', '/api/imports']);
  assert.equal(reader.board('a:nothing', 0, [], []), undefined);
});

test('an area with many files shows folders, and a large folder stays bounded and is paged', () => {
  const reader = graph();
  const kit = reader.board('a:web.ui', 0, [], [])!;
  assert.deepEqual(ids(kit.cards), ['f:web/src/ui/index.ts', 'd:web/src/ui/buttons', 'd:web/src/ui/forms', 'd:web/src/ui/tables', 'd:web/src/ui/layout', 'd:web/src/ui/feedback']);
  assert.equal(kit.cards[2]!.files, 8);
  const adapters = reader.board('a:adapters', 0, [], [])!;
  assert.deepEqual(ids(adapters.cards), ['f:adapters/registry.go', 'd:adapters/core', 'd:adapters/suppliers', 'd:adapters/formats']);
  assert.ok(adapters.focus.files > 400);
  assert.equal(reader.board('d:adapters/suppliers', 0, [], [])!.cards.length, 14);
  const formats = [0, 1, 2].map((page) => reader.board('d:adapters/formats', page, [], [])!);
  assert.deepEqual(formats.map((board) => [board.cards.length, board.moreCards, board.page, board.pages]), [[48, 82, 0, 3], [48, 82, 1, 3], [34, 96, 2, 3]]);
  assert.equal(new Set(formats.flatMap((board) => ids(board.cards))).size, 130);
  assert.equal(reader.board('d:adapters/formats', 9, [], [])!.page, 2);
  // The file of the shared row is used by two folders, which stand for 158 files.
  const row = reader.board('f:adapters/core/row.go', 0, [], [])!;
  assert.deepEqual(row.links.map((link) => [link.from, link.to, link.label]).sort(), [['d:adapters/formats', 'f:adapters/core/row.go', '130 imports'], ['d:adapters/formats', sym('adapters/core/row.go', 'Row'), '130 calls'], ['d:adapters/suppliers', 'f:adapters/core/row.go', '28 imports']]);
  // The row itself is used from 130 places. Its board and its details stay bounded and say how much they left out.
  const type = reader.board(sym('adapters/core/row.go', 'Row'), 0, [], [])!;
  assert.deepEqual([type.usedBy.length, type.moreUsedBy, type.links.length], [MAX_OUTSIDE_CARDS, 118, MAX_OUTSIDE_CARDS]);
  const item = reader.item(sym('adapters/core/row.go', 'Row'))!;
  assert.deepEqual([item.usedByTotal, item.usedBy.length], [130, MAX_NEIGHBORS]);
  // A file without definitions is the end of its own connections.
  const first = reader.board('f:adapters/formats/table_utf8_comma.go', 0, [], [])!;
  assert.deepEqual([first.cards.length, first.usedBy.length, first.moreUsedBy, ids(first.uses)], [0, 10, 0, ['d:adapters/core']]);
  assert.ok(first.links.every((link) => link.from === first.focus.id || link.to === first.focus.id));
  for (const board of [...formats, row, type, adapters]) assert.ok(board.cards.length <= MAX_BOARD_CARDS && board.usedBy.length <= MAX_OUTSIDE_CARDS && board.uses.length <= MAX_OUTSIDE_CARDS);
});

test('the filters of a board leave out statuses and kinds of connection', () => {
  const reader = graph();
  const shipped = reader.board('', 0, [], [Status.TEST, Status.LEGACY, Status.TOOLING])!;
  assert.deepEqual(ids(shipped.cards), ['a:web', 'a:server', 'a:worker', 'a:store', 'a:contract', 'a:adapters']);
  assert.equal(shipped.links.some((link) => link.from === 'a:tests' || link.to === 'a:legacy'), false);
  const quiet = reader.board('', 0, [LinkKind.HTTP, LinkKind.MESSAGE], [])!;
  assert.equal(quiet.links.some((link) => link.from === 'a:web' && link.to === 'a:server'), false);
  assert.equal(quiet.links.some((link) => link.from === 'a:server' && link.to === 'a:worker'), false);
  // An experiment inside the website is hidden with its status, and so is its connection to the tests.
  assert.equal(ids(reader.board('a:web', 0, [], [Status.EXPERIMENT])!.cards).includes('a:web.lab'), false);
  assert.equal(ids(reader.board('a:web', 0, [], [Status.EXPERIMENT])!.uses).includes('a:tests'), false);
  assert.equal(ids(reader.board('a:web', 0, [], [])!.uses).includes('a:tests'), true);
});

test('an item has its evidence, neighbours, symbols, findings and flows', () => {
  const reader = graph([], [{ path: 'web/src/screens/import-review.tsx', change: 'changed' }]);
  const file = reader.item('f:web/src/screens/import-review.tsx')!;
  assert.deepEqual([file.openPath, file.openLine, file.card.changed, file.card.findings, file.card.language], ['web/src/screens/import-review.tsx', 0, 1, 1, 'tsx']);
  assert.deepEqual(file.symbols.map((card) => card.label), ['ImportReview', 'ApproveButton', 'onApprove', 'RowTable']);
  assert.deepEqual(file.findings.map((finding) => finding.kind), ['large_file']);
  assert.deepEqual(file.flowIds, ['approve-import']);
  assert.deepEqual(ids(file.uses.map((n) => n.card)).sort(), ['a:web.api', 'a:web.ui', 'f:web/src/state/imports.ts']);
  assert.deepEqual(ids(file.usedBy.map((n) => n.card)), ['f:web/src/router.tsx']);
  const symbol = reader.item(sym('server/imports/approve.go', 'Approve'))!;
  assert.deepEqual([symbol.openPath, symbol.openLine, symbol.card.process, symbol.card.detailKind], ['server/imports/approve.go', 21, 'Server', 'function']);
  assert.deepEqual(symbol.evidence, [{ path: 'server/imports/approve.go', line: 21, endLine: 0, revision: meta.revision, note: 'Where Approve is defined.' }]);
  assert.deepEqual(symbol.flowIds, ['approve-import', 'apply-import']);
  const area = reader.item('a:server.http')!;
  assert.equal(area.endpoints.length, 10);
  assert.equal(area.describedBy, 'agent');
  assert.equal(reader.item('a:web')!.card.changed, 1);
  assert.equal(reader.item('t:import_jobs')!.card.detailKind, 'queue');
  assert.equal(reader.item('f:nothing'), undefined);
  // The changed file is listed with its area.
  assert.deepEqual(reader.summary().recentChanges, [{ itemId: 'f:web/src/screens/import-review.tsx', path: 'web/src/screens/import-review.tsx', change: 'changed', areaId: 'a:web.imports', taskId: '', note: '', route: '' }]);
});

test('a link opens into its single connections with evidence, and an inferred one names who stated it', () => {
  const reader = graph();
  const page = reader.connection('a:web', 'a:server', 0)!;
  assert.equal(page.total, 9);
  const approve = page.connections.find((one) => one.to.id === 'e:POST /api/imports/{id}/approve')!;
  assert.deepEqual([approve.from.id, approve.kind, approve.basis, approve.crossesProcess], [sym('web/src/api/imports.ts', 'approveImport'), LinkKind.HTTP, Basis.OBSERVED, true]);
  assert.deepEqual(approve.evidence.map((e) => [e.path, e.line]), [['web/src/api/imports.ts', 50]]);
  const stated = reader.connection('a:server', 'x:identity', 0)!.connections[0]!;
  assert.deepEqual([stated.basis, stated.statedBy, stated.evidence.length, stated.reason.length > 20], [Basis.INFERRED, 'agent', 0, true]);
  assert.equal(reader.connection('a:web', 'a:nothing', 0), undefined);
  assert.deepEqual(reader.connection('a:adapters', 'a:web', 0)!.total, 0);
});

test('search finds items by name, path and address, and a path is traced across processes', () => {
  const reader = graph();
  const found = reader.search('approve', []);
  assert.ok(found.total >= 5);
  assert.equal(found.hits[0]!.card.label, 'Approve');
  assert.equal(found.hits[0]!.boardId, 'f:server/imports/approve.go');
  assert.deepEqual(reader.search('approve', [Kind.ENDPOINT]).hits.map((hit) => hit.card.id), ['e:POST /api/imports/{id}/approve']);
  assert.equal(reader.search('table reader', []).hits.length, 40);
  assert.equal(reader.search('table reader', []).total, 130);
  assert.deepEqual(reader.search('  ', []), { hits: [], total: 0 });
  // The shortest way from the screen to the table is the one that reads an import.
  const read = reader.path('f:web/src/screens/import-review.tsx', 't:imports')!;
  assert.deepEqual(read.steps.map((step) => step.label), ['ImportReview', 'getImport', 'GET /api/imports/{id}', 'handleGetImport', 'GetImport', 'Imports table']);
  const path = reader.path(sym('web/src/screens/import-review.tsx', 'onApprove'), 't:import_jobs')!;
  assert.deepEqual(path.steps.map((step) => step.label), ['onApprove', 'approveImport', 'POST /api/imports/{id}/approve', 'handleApprove', 'Approve', 'Enqueue', 'Import jobs queue']);
  assert.deepEqual(path.steps.map((step) => step.crossesProcess), [false, false, true, false, false, false, false]);
  assert.equal(path.origin, 'traced');
  assert.equal(reader.path('x:mailer', 'a:web'), undefined);
});

test('the approval flow crosses from the website into the server and back, and the next flow into the worker', () => {
  const { flows, tour, findings, entryPoints, screens, processes, info } = graph().summary() as unknown as {
    flows: ReturnType<ReturnType<typeof graph>['summary']>['flows']; tour: unknown[]; findings: { severity: number }[]; entryPoints: unknown[]; screens: unknown[];
    processes: { id: string; label: string }[]; info: { counts: Record<string, number>; coverage: { filesTracked: number; filesMapped: number; gaps: unknown[] } };
  };
  assert.deepEqual(flows.map((flow) => flow.id), ['approve-import', 'apply-import', 'upload-file', 'sign-in']);
  const approve = flows[0]!.steps;
  assert.deepEqual(approve.map((step) => step.process), ['Website', 'Website', 'Server', 'Server', 'Server', '', '', '', '', 'Website']);
  assert.deepEqual(approve.map((step) => step.crossesProcess), [false, false, true, false, false, false, false, false, false, true]);
  assert.deepEqual(approve.map((step) => step.linkKind), [LinkKind.UNSPECIFIED, LinkKind.CALL, LinkKind.HTTP, LinkKind.CALL, LinkKind.CALL, LinkKind.CALL, LinkKind.STORE_WRITE, LinkKind.CALL, LinkKind.QUEUE, LinkKind.CALL]);
  assert.ok(approve.slice(1).every((step) => step.basis === Basis.OBSERVED && step.evidence.length === 1));
  const apply = flows[1]!.steps;
  assert.deepEqual([apply[3]!.label, apply[3]!.crossesProcess, apply[3]!.linkKind, apply[3]!.process], ['Run', true, LinkKind.QUEUE, 'Import worker']);
  assert.equal(flows[3]!.steps.find((step) => step.itemId === 'x:identity')!.basis, Basis.INFERRED);
  assert.deepEqual([tour.length, entryPoints.length, screens.length, processes.map((p) => [p.id, p.label])], [6, 6, 7, [['web', 'Website'], ['server', 'Server'], ['worker', 'Import worker']]]);
  assert.deepEqual([...new Set(findings.map((finding) => finding.severity))].sort(), [1, 2, 3]);
  assert.ok(info.counts.files! > 500 && info.counts.areas! >= 17 && info.counts.stores === 5 && info.counts.externals === 3 && info.counts.inferredConnections === 2 && info.counts.processConnections! >= 10);
  assert.equal(info.coverage.filesTracked, info.coverage.filesMapped + 3 + 32);
  assert.equal(info.coverage.gaps.length, 4);
});

test('corrections change the cards and the links, and one whose item is gone is kept and not applied', () => {
  const reader = graph([
    correction({ id: 'c1', kind: CorrectionKind.RENAME, itemId: 'a:web', text: 'Shop website' }),
    correction({ id: 'c2', kind: CorrectionKind.DESCRIBE, itemId: 'a:worker', text: 'Runs the slow work.' }),
    correction({ id: 'c3', kind: CorrectionKind.STATUS, itemId: 'a:web.lab', status: Status.LEGACY }),
    correction({ id: 'c4', kind: CorrectionKind.NOTE, itemId: 'a:store', text: 'Ask before changing a table.' }),
    correction({ id: 'c5', kind: CorrectionKind.ADD_LINK, itemId: 'a:worker', toItemId: 'x:objectstore', linkKind: LinkKind.EXTERNAL, text: 'The worker reads the kept file.' }),
    correction({ id: 'c6', kind: CorrectionKind.HIDE_LINK, itemId: 'a:ops', toItemId: 'a:legacy' }),
    correction({ id: 'c7', kind: CorrectionKind.MOVE, itemId: 'f:server/config/config.go', toItemId: 'a:ops' }),
    correction({ id: 'c8', kind: CorrectionKind.RENAME, itemId: 'a:gone', text: 'Nothing' }),
    correction({ id: 'c9', kind: CorrectionKind.MOVE, itemId: 'a:web', toItemId: 'a:web.api' }),
  ]);
  const board = reader.board('', 0, [], [])!;
  const web = board.cards.find((card) => card.id === 'a:web')!;
  assert.deepEqual([web.label, web.corrected], ['Shop website', true]);
  assert.equal(board.cards.find((card) => card.id === 'a:worker')!.summary, 'Runs the slow work.');
  const added = board.links.find((link) => link.from === 'a:worker' && link.to === 'x:objectstore')!;
  assert.deepEqual([added.basis, added.connections], [Basis.INFERRED, 1]);
  assert.equal(reader.connection('a:worker', 'x:objectstore', 0)!.connections[0]!.statedBy, 'person');
  assert.equal(board.links.some((link) => link.from === 'a:ops' && link.to === 'a:legacy'), false);
  assert.equal(graph().board('', 0, [], [])!.links.some((link) => link.from === 'a:ops' && link.to === 'a:legacy'), true);
  assert.equal(reader.item('a:web.lab')!.card.status, Status.LEGACY);
  assert.deepEqual(reader.item('a:store')!.notes, ['Ask before changing a table.']);
  assert.equal(ids(reader.board('a:ops', 0, [], [])!.cards).includes('f:server/config/config.go'), true);
  assert.equal(reader.item('a:web')!.describedBy, 'person');
  const listed = reader.summary().corrections;
  assert.deepEqual(listed.map((one) => one.applied), [true, true, true, true, true, true, true, false, false]);
  assert.equal(reader.info().corrections, 7);
});

test('a graph is exported as JSON and as Markdown, and a source file has each symbol on its line', () => {
  const reader = graph();
  const json = reader.export(ExportFormat.JSON);
  const document = JSON.parse(new TextDecoder().decode(json.data));
  assert.deepEqual([json.fileName, json.mediaType, document.schemaVersion, document.graph.title], ['dockside-architecture.json', 'application/json', 1, 'Dockside']);
  assert.deepEqual([document.items.length, document.connections.length], [748, 674]);
  const markdown = new TextDecoder().decode(reader.export(ExportFormat.MARKDOWN).data);
  assert.match(markdown, /^# Dockside\n/);
  assert.match(markdown, /### Approve an import/);
  assert.match(markdown, /3\. POST \/api\/imports\/\{id\}\/approve \(crosses into Server\)/);
  const lines = sourceText(docksideModel(), 'web/src/api/imports.ts')!.split('\n');
  assert.match(lines[47]!, /^export function approveImport\(\)/);
  assert.match(lines[49]!, /request\('POST', '\/api\/imports\/\{id\}\/approve'\)/);
  assert.equal(lines.length, 80);
});

// ---- the service -----------------------------------------------------------------------------

function open(options: Parameters<typeof architectureWorkspace>[0] = { stepMs: 0 }) {
  const workspace = architectureWorkspace(options);
  const transport = createRouterTransport(workspace.routes);
  let n = 0;
  return {
    workspace, control: workspace.control,
    api: createClient(ArchitectureService, transport), chats: createClient(ChatService, transport), agents: createClient(AgentService, transport),
    files: createClient(FileService, transport), session: createClient(SessionService, transport),
    key: (text = `key-${++n}`) => ({ headers: { 'Lgtm-Request-Key': text } }),
  };
}
const checkout = (repositoryId: string) => ({ place: { case: 'folderId' as const, value: 'folder-' + repositoryId } });
/** Reads messages of a watch until `done` says so, and ends the watch. */
async function watch<T>(stream: (signal: AbortSignal) => AsyncIterable<T>, done: (seen: T[]) => boolean): Promise<T[]> {
  const stop = new AbortController();
  const seen: T[] = [];
  try {
    for await (const message of stream(stop.signal)) { seen.push(message); if (done(seen)) break; }
  } catch (error) { if (!stop.signal.aborted) throw error; }
  stop.abort();
  return seen;
}
const stateOf = async (api: ReturnType<typeof open>['api'], repositoryId: string): Promise<ArchitectureState> => {
  const [first] = await watch((signal) => api.watchArchitecture({ repositoryId }, { signal }), () => true);
  assert.equal(first!.change.case, 'all');
  return (first!.change.value as { states: ArchitectureState[] }).states[0]!;
};

test('component placement follows tracked files across areas without ranked search', async () => {
  const { api } = open();
  const graphId = (await stateOf(api, sample.saved.id)).graph!.id;
  const componentPaths = ['web/src', 'web/src/api/client.ts', 'web/s', 'x'.repeat(1024)];
  const { board } = await api.getArchitectureBoard({ graphId, itemId: 'a:web.api', componentPaths });
  const [web, file, prefix, absent] = board!.components;
  for (const id of ['a:web', 'a:web.api', 'a:web.ui', 'a:web.imports']) assert.ok(web!.itemIds.includes(id), id);
  assert.deepEqual(file!.itemIds, ['f:web/src/api/client.ts', 'a:web.api', 'a:web']);
  assert.equal(file!.areaLabel, 'Calls to the server');
  assert.deepEqual(prefix!.itemIds, []);
  assert.deepEqual(absent!.itemIds, []);
  await assert.rejects(api.getArchitectureBoard({ graphId, componentPaths: ['x'.repeat(1025)] }), refuses(Code.InvalidArgument));
});

test('opening and reading start no job: only one repository has a graph, and the others show nothing', async () => {
  const { api, control, session } = open();
  assert.ok((await session.getServer({})).services.includes(ArchitectureService.typeName));
  const saved = await stateOf(api, sample.saved.id);
  assert.equal(saved.graph!.title, 'Dockside');
  assert.equal(saved.graph!.agentReviewed, true);
  assert.equal(saved.job, undefined);
  assert.deepEqual([saved.freshness!.stale, saved.freshness!.clientOnline, saved.freshness!.checked], [false, true, true]);
  assert.ok(saved.chatId && saved.agentId);
  for (const id of [sample.fresh.id, sample.small.id, 'a-repository-nobody-named']) {
    const state = await stateOf(api, id);
    assert.deepEqual([state.graph, state.job, state.freshness, state.chatId, state.history.length], [undefined, undefined, undefined, '', 0]);
  }
  const estimate = (await api.estimateArchitectureAnalysis({ repositoryId: sample.fresh.id, checkout: checkout(sample.fresh.id) })).estimate!;
  assert.ok(estimate.files > 500 && estimate.scanSecondsLow < estimate.scanSecondsHigh && estimate.agentMinutesLow < estimate.agentMinutesHigh && estimate.filesCached === 0);
  assert.ok((await api.estimateArchitectureAnalysis({ repositoryId: sample.saved.id, checkout: checkout(sample.saved.id) })).estimate!.filesCached > 500);
  const board = (await api.getArchitectureBoard({ graphId: saved.graph!.id })).board!;
  assert.deepEqual([board.cards.length, board.uses.length], [9, 8]);
  await api.getArchitectureGraph({ repositoryId: sample.saved.id });
  await assert.rejects(api.getArchitectureGraph({ repositoryId: sample.small.id }), refuses(Code.NotFound));
  // The graph of one repository cannot be read as the graph of another.
  await assert.rejects(api.getArchitectureGraph({ repositoryId: sample.small.id, graphId: saved.graph!.id }), refuses(Code.NotFound));
  control.advance(20);
  assert.equal(control.jobs().length, 0);
  assert.deepEqual([...new Set(control.calls.map((call) => call.method))], ['WatchArchitecture', 'EstimateArchitectureAnalysis', 'GetArchitectureBoard', 'GetArchitectureGraph']);
});

test('a job with an agent runs through its stages once, cannot be started twice, and saves a graph', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.fresh.id;
  const request = { repositoryId, checkout: checkout(repositoryId), useAgent: true, ...sample.account };
  await assert.rejects(api.startArchitectureAnalysis(request), refuses(Code.InvalidArgument));
  await assert.rejects(api.startArchitectureAnalysis({ ...request, harness: '' }, key()), refuses(Code.InvalidArgument));
  await assert.rejects(api.startArchitectureAnalysis({ repositoryId }, key()), refuses(Code.InvalidArgument));
  assert.equal(control.jobs().length, 0);
  const first = await api.startArchitectureAnalysis(request, key('start-1'));
  assert.deepEqual([first.alreadyRunning, first.job!.state, first.job!.stage, first.job!.filesDone, first.job!.useAgent, first.job!.clientName], [false, JobState.RUNNING, Stage.SCANNING, 0, true, 'Workbench']);
  // The same request key returns the same job, and another key while the job runs starts nothing.
  const again = await api.startArchitectureAnalysis(request, key('start-1'));
  assert.deepEqual([again.alreadyRunning, again.job!.id], [false, first.job!.id]);
  const second = await api.startArchitectureAnalysis(request, key('start-2'));
  assert.deepEqual([second.alreadyRunning, second.job!.id], [true, first.job!.id]);
  assert.equal(control.jobs().length, 1);
  const seen: { stage: Stage; files: number; tokens: bigint; usd: bigint }[] = [];
  for (let step = 0; step < 40 && control.state(repositoryId).job!.state === JobState.RUNNING; step++) {
    control.advance();
    const job = control.state(repositoryId).job!;
    if (job.state === JobState.RUNNING) seen.push({ stage: job.stage, files: job.filesDone, tokens: job.tokens, usd: job.estimatedUsdMicros });
  }
  assert.deepEqual(seen.map((one) => one.stage), [...Array(6).fill(Stage.SCANNING), Stage.TRANSFERRING, ...Array(5).fill(Stage.PLANNING), Stage.BUILDING, Stage.BUILDING]);
  assert.deepEqual(seen.slice(0, 6).map((one) => one.files), [...seen.slice(0, 6).map((one) => one.files)].sort((a, b) => a - b));
  assert.equal(seen[5]!.files, first.job!.filesTotal);
  assert.ok(seen[7]!.tokens > 0n && seen[11]!.tokens > seen[7]!.tokens && seen[11]!.usd > seen[7]!.usd);
  const state = await stateOf(api, repositoryId);
  assert.deepEqual([state.job!.state, state.job!.graphId, state.job!.priced, !!state.job!.finishedAt], [JobState.SUCCEEDED, state.graph!.id, true, true]);
  assert.deepEqual([state.graph!.repositoryId, state.graph!.jobId, state.graph!.agentReviewed, state.graph!.revision], [repositoryId, first.job!.id, true, first.job!.revision]);
  assert.ok(state.chatId && state.agentId);
  assert.equal((await api.getArchitectureBoard({ graphId: state.graph!.id })).board!.cards.length, 9);
  // A finished job does not block the next one, and the old key still names the old job.
  assert.equal((await api.startArchitectureAnalysis(request, key('start-1'))).job!.id, first.job!.id);
  assert.equal(control.jobs().length, 1);
});

test('the watch sends every step of a job in the shared watch shape', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.small.id;
  const messages = watch((signal) => api.watchArchitecture({ repositoryId }, { signal }), (seen) => {
    const last = seen.at(-1)!;
    if (seen.length === 1) void api.startArchitectureAnalysis({ repositoryId, checkout: checkout(repositoryId) }, key()).then(() => control.advance());
    else if (last.change.case === 'saved' && last.change.value.job?.state === JobState.RUNNING) queueMicrotask(() => control.advance());
    return last.change.case === 'saved' && last.change.value.job?.state === JobState.SUCCEEDED;
  });
  const seen = await messages;
  assert.equal(seen[0]!.change.case, 'all');
  assert.ok(seen.slice(1).every((message) => message.change.case === 'saved'));
  const positions = seen.map((message) => message.position!.value);
  assert.deepEqual(positions, [...positions].sort((a, b) => Number(a - b)));
  assert.equal(new Set(positions.slice(1)).size, positions.length - 1);
  const last = seen.at(-1)!.change.value as ArchitectureState;
  // A scan without an agent skips planning, uses no tokens and says that no agent reviewed the boundaries.
  assert.deepEqual([last.graph!.title, last.graph!.agentReviewed, last.job!.tokens, last.job!.warnings.length, last.chatId], ['Fieldnotes', false, 0n, 1, '']);
  assert.equal(seen.some((message) => message.change.case === 'saved' && message.change.value.job?.stage === Stage.PLANNING), false);
});

test('a job can be cancelled at any stage, and a failure leaves the repository ready for a retry', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.fresh.id;
  const request = { repositoryId, checkout: checkout(repositoryId), useAgent: true, ...sample.account };
  for (const steps of [0, 3, 7, 9, 13]) {
    const { job } = await api.startArchitectureAnalysis(request, key());
    control.advance(steps);
    await assert.rejects(api.cancelArchitectureAnalysis({ jobId: job!.id }), refuses(Code.InvalidArgument));
    const cancelled = (await api.cancelArchitectureAnalysis({ jobId: job!.id }, key())).job!;
    assert.deepEqual([cancelled.state, !!cancelled.finishedAt], [JobState.CANCELLED, true]);
    control.advance(20);
    assert.deepEqual([control.state(repositoryId).job!.state, control.state(repositoryId).graph], [JobState.CANCELLED, undefined]);
  }
  await assert.rejects(api.cancelArchitectureAnalysis({ jobId: 'no-such-job' }, key()), refuses(Code.NotFound));
  for (const [kind, stage] of [[FailureKind.SCAN, Stage.SCANNING], [FailureKind.TOO_LARGE, Stage.TRANSFERRING], [FailureKind.INTERRUPTED, Stage.BUILDING]] as const) {
    control.failNext(kind);
    const { job } = await api.startArchitectureAnalysis(request, key());
    assert.equal(job!.failure, FailureKind.UNSPECIFIED);
    control.advance(20);
    const failed = control.state(repositoryId).job!;
    assert.deepEqual([failed.state, failed.failure, failed.stage, failed.failureSentence.length > 10, control.state(repositoryId).graph], [JobState.FAILED, kind, stage, true, undefined]);
  }
  // The retry is a new job, and it succeeds.
  const retry = await api.startArchitectureAnalysis(request, key());
  control.advance(20);
  assert.deepEqual([retry.alreadyRunning, control.state(repositoryId).job!.state, control.jobs().length], [false, JobState.SUCCEEDED, 9]);
});

test('an agent without boundaries leaves an incomplete folder map or keeps the good map, and Retry skips the scan', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.fresh.id;
  const request = { repositoryId, checkout: checkout(repositoryId), useAgent: true, ...sample.account };
  await assert.rejects(api.startArchitectureAnalysis({ ...request, retry: true }, key()), refuses(Code.FailedPrecondition));
  control.failNext(FailureKind.AGENT, 'The agent ended its turn twice without submitting boundaries.');
  await api.startArchitectureAnalysis(request, key());
  control.advance(20);
  const first = control.state(repositoryId);
  assert.deepEqual([first.job!.state, first.job!.retryAvailable, first.graph?.analysis, first.graph?.incompleteSentence],
    [JobState.SUCCEEDED, true, Analysis.FOLDERS, 'The agent ended its turn twice without submitting boundaries.']);
  const retried = (await api.startArchitectureAnalysis({ ...request, retry: true }, key())).job!;
  assert.deepEqual([retried.retry, retried.stage], [true, Stage.PLANNING]);
  control.advance(20);
  const good = control.state(repositoryId);
  assert.deepEqual([good.job!.state, good.graph?.analysis], [JobState.SUCCEEDED, Analysis.COMPLETE]);
  // With a good map, the next agent without boundaries fails and the map stays.
  control.failNext(FailureKind.AGENT);
  await api.startArchitectureAnalysis(request, key());
  control.advance(20);
  const kept = control.state(repositoryId);
  assert.deepEqual([kept.job!.state, kept.job!.failure, kept.job!.retryAvailable, kept.graph?.id], [JobState.FAILED, FailureKind.AGENT, true, good.graph?.id]);
});

test('a refresh keeps the old graph readable, then saves a new revision with the changed files', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.saved.id;
  const before = control.state(repositoryId).graph!;
  control.stale(repositoryId, ['server/imports/approve.go', 'web/src/api/imports.ts', 'docs/imports.md']);
  const stale = (await stateOf(api, repositoryId)).freshness!;
  assert.deepEqual([stale.stale, stale.changedFiles, stale.paths.length, stale.revision !== before.revision], [true, 3, 3, true]);
  const { job } = await api.startArchitectureAnalysis({ repositoryId, checkout: checkout(repositoryId), refresh: true }, key());
  assert.deepEqual([job!.refresh, job!.filesReused > 500], [true, true]);
  control.advance(2);
  // While the job runs, the page still reads the graph that it shows.
  assert.equal(control.state(repositoryId).graph!.id, before.id);
  assert.equal((await api.getArchitectureBoard({ graphId: before.id, itemId: 'a:server' })).board!.focus!.label, 'Server');
  control.advance(20);
  const after = await stateOf(api, repositoryId);
  assert.deepEqual([after.job!.state, after.graph!.id !== before.id, after.graph!.revision, after.freshness!.stale, after.history.map((info) => info.id)],
    [JobState.SUCCEEDED, true, stale.revision, false, [before.id]]);
  const { graph: summary } = await api.getArchitectureGraph({ repositoryId });
  assert.deepEqual(summary!.recentChanges.map((change) => [change.path, change.change, change.areaId]),
    [['server/imports/approve.go', 'changed', 'a:server.imports'], ['web/src/api/imports.ts', 'changed', 'a:web.api'], ['docs/imports.md', 'changed', '']]);
  assert.equal((await api.getArchitectureBoard({ graphId: after.graph!.id, itemId: 'a:server' })).board!.focus!.changed, 1);
  // The earlier graph stays readable by its identifier.
  assert.equal((await api.getArchitectureGraph({ repositoryId, graphId: before.id })).graph!.info!.revision, before.revision);
});

test('a refresh after a team task groups its changed files under the task, and each changed card carries its own note', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.saved.id;
  // The saved sample already names the task behind two of its three changes. The person added that task, so it holds a request.
  const sampled = (await api.getArchitectureGraph({ repositoryId })).graph!;
  assert.deepEqual(Object.fromEntries(sampled.recentChanges.map((change) => [change.path, change.taskId])),
    { 'server/imports/approve.go': 'task-sample-approve', 'store/migrations/0002_queue.sql': '', 'web/src/screens/import-review.tsx': 'task-sample-approve' });
  assert.deepEqual(sampled.recentWork.map((work) => [work.taskId, work.changes, work.asked]), [['task-sample-approve', 2, 'Let me approve or reject an import after I read its rows.']]);
  // Each changed card of the sample has its own note, and the change that no task explains has none.
  const sampleNotes = Object.fromEntries(sampled.recentChanges.map((change) => [change.path, change.note]));
  assert.notEqual(sampleNotes['server/imports/approve.go'], sampleNotes['web/src/screens/import-review.tsx']);
  assert.ok(sampleNotes['server/imports/approve.go'] && sampleNotes['web/src/screens/import-review.tsx']);
  assert.equal(sampleNotes['store/migrations/0002_queue.sql'], '');
  // Two tasks that leads planned: neither holds a request of the person. The newer one has a note for one of its two cards.
  const older = { taskId: 'task-older', label: '5.1', title: 'Queue approved imports', asked: '', done: 'The approval puts the import in the queue.', commits: ['1'.repeat(40)], paths: ['server/imports/approve.go'] };
  const newer = {
    taskId: 'task-newer', label: '5.2', title: 'Show the queue', asked: '', done: 'The imports client reads the queue.', commits: ['2'.repeat(40)],
    paths: ['web/src/api/imports.ts', 'server/imports/approve.go'],
    notes: { 'server/imports/approve.go': 'Puts each approved import at the end of the queue, which the page now lists.' },
    routes: { 'e:POST /api/imports/{id}/approve': 'Now answers once the import waits in the queue, instead of after it ran.', 'e:GET /api/imports': '' },
  };
  control.finishTask(repositoryId, older);
  control.finishTask(repositoryId, newer);
  control.stale(repositoryId, ['server/imports/approve.go', 'web/src/api/imports.ts', 'docs/imports.md']);
  await api.startArchitectureAnalysis({ repositoryId, checkout: checkout(repositoryId), refresh: true }, key());
  control.advance(20);
  const after = control.state(repositoryId).graph!;
  const { graph: summary } = await api.getArchitectureGraph({ repositoryId });
  // The newest task whose commit touched a file explains it. A file that no task names stays among the other changes.
  const files = summary!.recentChanges.filter((change) => !change.route);
  assert.deepEqual(Object.fromEntries(files.map((change) => [change.path, change.taskId])),
    { 'server/imports/approve.go': 'task-newer', 'web/src/api/imports.ts': 'task-newer', 'docs/imports.md': '' });
  // Two routes changed through the task: one carries its own note, the other none. Neither counts as a changed file.
  assert.deepEqual(summary!.recentChanges.filter((change) => change.route).map((change) => [change.itemId, change.route, change.taskId, change.note]), [
    ['e:POST /api/imports/{id}/approve', 'POST /api/imports/{id}/approve', 'task-newer', 'Now answers once the import waits in the queue, instead of after it ran.'],
    ['e:GET /api/imports', 'GET /api/imports', 'task-newer', ''],
  ]);
  assert.deepEqual(summary!.recentWork.map((work) => [work.taskId, work.label, work.asked, work.done, work.changes]),
    [['task-newer', '5.2', '', 'The imports client reads the queue.', 2]]);
  // An area names the task inside it and carries no note; no card repeats the task's words.
  const board = (await api.getArchitectureBoard({ graphId: after.id, itemId: '' })).board!;
  const areas = Object.fromEntries(board.cards.map((card) => [card.id, [card.changeNote, card.changeTaskId]]));
  assert.deepEqual(areas['a:server'], ['', 'task-newer']);
  assert.deepEqual(areas['a:web'], ['', 'task-newer']);
  // The Recent work board holds the changed files together: the card with a note shows it, the card without one shows none.
  const focused = (await api.getArchitectureBoard({ graphId: after.id, itemIds: summary!.recentChanges.map((change) => change.itemId).filter(Boolean) })).board!;
  assert.deepEqual(focused.cards.map((card) => [card.id, card.changeNote, card.changed]), [
    ['f:server/imports/approve.go', 'Puts each approved import at the end of the queue, which the page now lists.', 1], ['f:web/src/api/imports.ts', '', 1],
    ['e:POST /api/imports/{id}/approve', 'Now answers once the import waits in the queue, instead of after it ran.', 1], ['e:GET /api/imports', '', 1],
  ]);
  // The tasks are used once: the next refresh names no task.
  await api.startArchitectureAnalysis({ repositoryId, checkout: checkout(repositoryId), refresh: true }, key());
  control.advance(20);
  assert.deepEqual((await api.getArchitectureGraph({ repositoryId })).graph!.recentWork, []);
});

test('an offline client keeps the graph readable and refuses a start, and unpriced tokens carry no price', async () => {
  const { api, control, key, files } = open();
  const repositoryId = sample.saved.id;
  control.set({ clientOffline: true });
  const state = await stateOf(api, repositoryId);
  assert.deepEqual([state.freshness!.clientOnline, state.freshness!.checked, !!state.graph], [false, false, true]);
  assert.equal((await api.getArchitectureBoard({ graphId: state.graph!.id, itemId: 'a:web' })).board!.cards.length, 8);
  assert.equal((await files.listCheckouts({ repositoryId })).checkouts[0]!.online, false);
  await assert.rejects(api.startArchitectureAnalysis({ repositoryId, checkout: checkout(repositoryId) }, key()), refuses(Code.FailedPrecondition));
  await assert.rejects(api.estimateArchitectureAnalysis({ repositoryId, checkout: checkout(repositoryId) }), refuses(Code.Unavailable));
  assert.equal(control.jobs().length, 0);
  control.set({ clientOffline: false, unpriced: true });
  // A client that goes offline during the scan fails the job with that reason.
  const fresh = { repositoryId: sample.fresh.id, checkout: checkout(sample.fresh.id), useAgent: true, ...sample.account };
  await api.startArchitectureAnalysis(fresh, key());
  control.advance(2);
  control.set({ clientOffline: true });
  control.advance();
  assert.deepEqual([control.state(sample.fresh.id).job!.state, control.state(sample.fresh.id).job!.failure], [JobState.FAILED, FailureKind.CLIENT_OFFLINE]);
  control.set({ clientOffline: false });
  await api.startArchitectureAnalysis(fresh, key());
  control.advance(20);
  const job = control.state(sample.fresh.id).job!;
  assert.deepEqual([job.state, job.priced, job.estimatedUsdMicros, job.tokens > 0n], [JobState.SUCCEEDED, false, 0n, true]);
});

test('a question to an offline client is refused with the name of the client, and reaches no agent', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.saved.id;
  const graphId = control.state(repositoryId).graph!.id;
  const name = (await api.getArchitectureGraph({ repositoryId })).graph!.info!.clientName;
  assert.equal(name, 'Workbench');
  control.set({ clientOffline: true });
  const named = (error: unknown) => error instanceof ConnectError && error.code === Code.Unavailable &&
    error.rawMessage === 'The client Workbench is offline, so the Architecture agent cannot answer.';
  await assert.rejects(api.askArchitecture({ repositoryId, graphId, text: 'What happens after I approve an import?' }, key()), named);
  await assert.rejects(api.askArchitecture({ repositoryId, text: 'Where is the approval stored?', ...sample.account }, key()), named);
  control.advance();
  assert.equal(control.state(repositoryId).answers.length, 0);
  // The same question is answered once the client is online again.
  control.set({ clientOffline: false });
  await api.askArchitecture({ repositoryId, graphId, text: 'What happens after I approve an import?' }, key());
  control.advance();
  assert.equal(control.state(repositoryId).answers.length, 1);
});

test('a correction is saved, shown on boards and items, replaced and removed', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.saved.id;
  const graphId = control.state(repositoryId).graph!.id;
  await assert.rejects(api.saveArchitectureCorrection({ repositoryId, correction: { itemId: 'a:web' } }, key()), refuses(Code.InvalidArgument));
  await assert.rejects(api.saveArchitectureCorrection({ repositoryId, correction: { id: 'unknown', kind: CorrectionKind.RENAME, itemId: 'a:web' } }, key()), refuses(Code.NotFound));
  await assert.rejects(api.saveArchitectureCorrection({ repositoryId, correction: { kind: CorrectionKind.NOTE, itemId: 'a:web', text: 'x'.repeat(2001) } }, key()), refuses(Code.InvalidArgument));
  const saved = (await api.saveArchitectureCorrection({ repositoryId, correction: { kind: CorrectionKind.RENAME, itemId: 'a:web', text: 'Shop website' } }, key())).correction!;
  assert.deepEqual([saved.applied, !!saved.id, !!saved.createdAt], [true, true, true]);
  assert.equal((await api.getArchitectureBoard({ graphId })).board!.cards[0]!.label, 'Shop website');
  assert.equal((await api.getArchitectureItem({ graphId, itemId: 'a:web' })).item!.corrections.length, 1);
  assert.equal((await stateOf(api, repositoryId)).graph!.corrections, 1);
  await api.saveArchitectureCorrection({ repositoryId, correction: { id: saved.id, kind: CorrectionKind.RENAME, itemId: 'a:web', text: 'Storefront' } }, key());
  const replaced = await stateOf(api, repositoryId);
  assert.equal(replaced.graph!.id, graphId);
  assert.equal(replaced.graph!.corrections, 1);
  assert.equal(replaced.correctionsVersion, 2n);
  const gone = (await api.saveArchitectureCorrection({ repositoryId, correction: { kind: CorrectionKind.NOTE, itemId: 'a:removed-long-ago', text: 'Kept.' } }, key())).correction!;
  assert.equal(gone.applied, false);
  const { graph: summary } = await api.getArchitectureGraph({ repositoryId });
  assert.deepEqual(summary!.corrections.map((one) => [one.text, one.applied]), [['Storefront', true], ['Kept.', false]]);
  // A correction outlives a refresh.
  await api.startArchitectureAnalysis({ repositoryId, checkout: checkout(repositoryId), refresh: true }, key());
  control.advance(20);
  const next = control.state(repositoryId).graph!.id;
  assert.notEqual(next, graphId);
  assert.equal((await api.getArchitectureBoard({ graphId: next })).board!.cards[0]!.label, 'Storefront');
  await api.removeArchitectureCorrection({ repositoryId, correctionId: saved.id }, key());
  await api.removeArchitectureCorrection({ repositoryId, correctionId: saved.id }, key());
  assert.equal((await api.getArchitectureBoard({ graphId: next })).board!.cards[0]!.label, 'Website');
});

test('a step of a flow and a stop of the tour are edited, replaced, and kept through a refresh', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.saved.id;
  const { graph: first } = await api.getArchitectureGraph({ repositoryId });
  const flow = first!.flows.find((one) => one.origin !== 'person')!;
  const [one, two] = [flow.steps[1]!, flow.steps[2]!];
  const stop = first!.tour[1]!;
  const edit = (more: Record<string, unknown>) => api.saveArchitectureCorrection({ repositoryId, correction: { kind: CorrectionKind.EDIT_FLOW_STEP, flowId: flow.id, ...more } }, key());
  await assert.rejects(edit({ itemId: one.itemId, flowId: 'saved:x' }), refuses(Code.InvalidArgument));
  await assert.rejects(edit({ itemId: one.itemId, flowId: 'nowhere' }), refuses(Code.NotFound));
  await assert.rejects(edit({ itemId: one.itemId, step: 1, text: 'x'.repeat(401) }), refuses(Code.InvalidArgument));
  await assert.rejects(api.saveArchitectureCorrection({ repositoryId, correction: { kind: CorrectionKind.EDIT_TOUR_STOP, itemId: stop.itemId, step: 1, title: ' ' } }, key()), refuses(Code.InvalidArgument));
  const step = (await edit({ itemId: one.itemId, toItemId: two.itemId, step: 1, text: 'The person says so.' })).correction!;
  const tour = (await api.saveArchitectureCorrection({ repositoryId, correction: { kind: CorrectionKind.EDIT_TOUR_STOP, itemId: stop.itemId, step: 1, title: 'Look here', text: 'A note of the person.' } }, key())).correction!;
  assert.deepEqual([step.applied, tour.applied], [true, true]);
  const shown = async () => {
    const { graph } = await api.getArchitectureGraph({ repositoryId });
    const steps = graph!.flows.find((one) => one.id === flow.id)!.steps;
    return [steps[1]!.itemId, steps[1]!.note, steps[1]!.correctionId, graph!.tour[1]!.title, graph!.tour[1]!.note, graph!.tour[1]!.correctionId];
  };
  assert.deepEqual(await shown(), [two.itemId, 'The person says so.', step.id, 'Look here', 'A note of the person.', tour.id]);
  // Editing the step again replaces the edit, and the item that the step showed first stays its key.
  await edit({ id: step.id, itemId: one.itemId, toItemId: one.itemId, step: 1, text: 'Back to the first item.' });
  assert.deepEqual((await shown()).slice(0, 3), [one.itemId, 'Back to the first item.', step.id]);
  await api.startArchitectureAnalysis({ repositoryId, checkout: checkout(repositoryId), refresh: true }, key());
  control.advance(20);
  assert.deepEqual(await shown(), [one.itemId, 'Back to the first item.', step.id, 'Look here', 'A note of the person.', tour.id]);
  // An edit whose step is gone is kept and not applied.
  const lost = graph([correction({ id: 'c1', kind: CorrectionKind.EDIT_FLOW_STEP, flowId: flow.id, step: 1, itemId: 'a:gone', toItemId: 'a:gone', text: 'Lost.' })]);
  assert.equal(lost.summary().corrections[0]!.applied, false);
});

test('search, a traced path, the details of a link and both exports answer over the wire', async () => {
  const { api, control } = open();
  const graphId = control.state(sample.saved.id).graph!.id;
  assert.equal((await api.searchArchitecture({ graphId, query: 'approve', kinds: [Kind.ENDPOINT] })).hits[0]!.card!.address, '/api/imports/{id}/approve');
  await assert.rejects(api.searchArchitecture({ graphId, query: 'x'.repeat(201) }), refuses(Code.InvalidArgument));
  const { flow } = await api.traceArchitecturePath({ graphId, from: 'a:web.imports', to: 't:import_jobs' });
  assert.deepEqual([flow!.steps.at(-1)!.label, flow!.steps.some((step) => step.crossesProcess)], ['Import jobs queue', true]);
  assert.equal((await api.traceArchitecturePath({ graphId, from: 'x:mailer', to: 'a:web' })).flow, undefined);
  await assert.rejects(api.traceArchitecturePath({ graphId, from: 'a:web', to: 'a:nothing' }), refuses(Code.NotFound));
  assert.equal((await api.getArchitectureConnection({ graphId, from: 'a:web', to: 'a:server' })).total, 9);
  await assert.rejects(api.getArchitectureItem({ graphId, itemId: 'f:nothing' }), refuses(Code.NotFound));
  await assert.rejects(api.getArchitectureBoard({ graphId: 'graph-nothing' }), refuses(Code.NotFound));
  for (const [format, name, media] of [[ExportFormat.JSON, 'dockside-architecture.json', 'application/json'], [ExportFormat.MARKDOWN, 'dockside-architecture.md', 'text/markdown; charset=utf-8']] as const) {
    const parts = await watch((signal) => api.exportArchitecture({ graphId, format }, { signal }), () => false);
    assert.deepEqual([parts[0]!.fileName, parts[0]!.mediaType], [name, media]);
    assert.ok(parts.every((part) => part.data.length <= 256 * 1024));
    const text = new TextDecoder().decode(Buffer.concat(parts.map((part) => part.data)));
    if (format === ExportFormat.JSON) { assert.ok(parts.length > 1); assert.equal(JSON.parse(text).schemaVersion, 1); } else assert.match(text, /## Findings/);
  }
  await assert.rejects(watch((signal) => api.exportArchitecture({ graphId }, { signal }), () => false), refuses(Code.InvalidArgument));
});

test('a page for any browser opens offline, holds the chosen parts only, and names no client or private file', async () => {
  const { api, control } = open();
  const graphId = control.state(sample.saved.id).graph!.id;
  const clientName = (await api.getArchitectureGraph({ repositoryId: sample.saved.id })).graph!.info!.clientName;
  assert.ok(clientName.length > 2);
  const page = async (contents?: { flows?: boolean; notes?: boolean; recentWork?: boolean; health?: boolean }) => {
    const parts = await watch((signal) => api.exportArchitecture({ graphId, format: ExportFormat.HTML, ...(contents && { contents }) }, { signal }), () => false);
    assert.deepEqual([parts[0]!.fileName, parts[0]!.mediaType], ['dockside-architecture.html', 'text/html; charset=utf-8']);
    const html = new TextDecoder().decode(Buffer.concat(parts.map((part) => part.data)));
    const data = JSON.parse(/<script type="application\/json" id="architecture-data">([^<]*)<\/script>/.exec(html)![1]!);
    return { html, data };
  };
  const all = await page({ flows: true, notes: true, recentWork: true, health: true });
  for (const banned of ['http://', 'https://', 'src=', 'href=', '@import', clientName]) assert.ok(!all.html.includes(banned), banned);
  assert.match(all.html, /content="default-src &#39;none&#39;; script-src &#39;sha256-/);
  assert.equal(all.data.items[0].id, 'sys');
  type Item = { id: string; k: string; p: number; f?: string; d?: string; t?: string };
  const items: Item[] = all.data.items;
  assert.ok(items.some((item) => item.id === 'a:web') && items.every((item) => !item.f?.startsWith('/')));
  // The definitions of a file stand under it with their kind, and the technical sentences are there for the switch.
  const definitions = items.filter((item) => item.k === 'symbol');
  assert.ok(definitions.length > 0 && definitions.every((item) => items[item.p]!.k === 'file' && items[item.p]!.f === item.f && !!item.d));
  assert.ok(definitions.some((item) => item.id === 's:server/http/imports.go#handleApprove'));
  assert.match(items.find((item) => item.id === 'a:web')!.t ?? '', /Preact/);
  assert.ok(all.data.links.length > 0 && all.data.tour.length > 0 && all.data.flows.length > 0);
  assert.deepEqual([all.data.contents.flows, all.data.contents.health], [true, true]);
  const none = await page();
  assert.deepEqual([none.data.flows.length, none.data.findings.length, none.data.changes.length, none.data.contents], [0, 0, 0, { flows: false, notes: false, recent: false, health: false }]);
  assert.ok(!none.html.includes(all.data.flows[0].t));
  assert.equal(none.data.items.length, all.data.items.length);
});

test('a page and a JSON file carry the recent work grouped by task only when it is chosen, and a task sentence with a path or code stays out', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.saved.id;
  const file = async (format: ExportFormat, recentWork: boolean, more: { flows?: boolean; notes?: boolean; health?: boolean } = {}) => {
    const graphId = control.state(repositoryId).graph!.id;
    const parts = await watch((signal) => api.exportArchitecture({ graphId, format, contents: { ...more, recentWork } }, { signal }), () => false);
    const text = new TextDecoder().decode(Buffer.concat(parts.map((part) => part.data)));
    return { text, data: format === ExportFormat.HTML ? JSON.parse(/<script type="application\/json" id="architecture-data">([^<]*)<\/script>/.exec(text)![1]!) : JSON.parse(text) };
  };
  // The saved sample names the task behind two of its three changes.
  const page = (await file(ExportFormat.HTML, true)).data;
  assert.deepEqual(page.work, [{ id: 'task-sample-approve', l: '4.2', t: 'Approve an import from the review screen',
    a: 'Let me approve or reject an import after I read its rows.', d: 'The review screen sends the decision, and the server applies an approved import.' }]);
  assert.deepEqual(Object.fromEntries(page.changes.map((c: { f: string; w?: number }) => [c.f, c.w ?? 0])),
    { 'web/src/screens/import-review.tsx': 1, 'server/imports/approve.go': 1, 'store/migrations/0002_queue.sql': 0 });
  const noted = (page.items as { id: string; w?: number; cn?: string }[]).filter((item) => item.w);
  // Each changed card carries its own distinct note, and an area names the task without a note.
  assert.deepEqual(noted.find((item) => item.id === 'f:server/imports/approve.go')?.cn, 'Applies an approved import and drops a rejected one, which is what the decision on the review screen needed.');
  assert.deepEqual(noted.find((item) => item.id === 'f:web/src/screens/import-review.tsx')?.cn, 'Now shows an approve and a reject button under the rows, so that the person decides after reading them.');
  assert.equal(noted.find((item) => item.id === 'a:web')?.cn, undefined);
  assert.ok(noted.some((item) => item.id === 'a:web') && !noted.some((item) => item.id === 'f:store/migrations/0002_queue.sql'));
  const json = (await file(ExportFormat.JSON, true)).data;
  assert.deepEqual(json.recentWork.map((w: { taskId: string; label: string; commits: string[] }) => [w.taskId, w.label, w.commits.length]), [['task-sample-approve', '4.2', 1]]);
  assert.equal(json.items.find((item: { id: string }) => item.id === 'f:server/imports/approve.go').changeNote, 'Applies an approved import and drops a rejected one, which is what the decision on the review screen needed.');
  assert.equal(json.items.find((item: { id: string }) => item.id === 'f:web/src/screens/import-review.tsx').changeNote, 'Now shows an approve and a reject button under the rows, so that the person decides after reading them.');
  const approve = json.recentChanges.find((c: { path: string }) => c.path === 'server/imports/approve.go');
  assert.deepEqual([approve.taskId, approve.note], ['task-sample-approve', 'Applies an approved import and drops a rejected one, which is what the decision on the review screen needed.']);

  // Without the recent work, no word of the task is anywhere in either file.
  const words = ['task-sample-approve', '"4.2"', 'Approve an import from the review screen', 'Let me approve or reject', 'The review screen sends the decision',
    'Applies an approved import', 'Now shows an approve and a reject button',
    '4f1c2d9e7b3a5c6d8e9f0a1b2c3d4e5f6a7b8c9d', 'changeNote', 'changeTaskId', 'taskId'];
  for (const format of [ExportFormat.HTML, ExportFormat.JSON]) {
    for (const more of [{}, { flows: true, notes: true, health: true }]) {
      const { text } = await file(format, false, more);
      for (const word of words) assert.ok(!text.includes(word), `${ExportFormat[format]} without the recent work holds ${word}`);
    }
  }

  // A task whose title names a home path, whose goal is a line of a chat and whose summary is a line of code keeps only its label,
  // and a note that names a home path stays out too.
  control.finishTask(repositoryId, { taskId: 'task-leaky', label: '6.1', title: 'Fix the loader in /home/someone/dockside', asked: 'Claude: make the queue work',
    done: 'importQueue.enqueue(job); was missing.', commits: ['6'.repeat(40)], paths: ['web/src/api/imports.ts'],
    notes: { 'web/src/api/imports.ts': 'Reads the queue that /home/someone/dockside keeps for the page.' } });
  control.stale(repositoryId, ['web/src/api/imports.ts']);
  await api.startArchitectureAnalysis({ repositoryId, checkout: checkout(repositoryId), refresh: true }, key());
  control.advance(20);
  const leaky = await file(ExportFormat.HTML, true);
  assert.deepEqual(leaky.data.work, [{ id: 'task-leaky', l: '6.1' }]);
  // An empty sentence and an empty change note stay out, and nothing takes their place.
  assert.ok((leaky.data.items as { w?: number; cn?: string }[]).some((item) => item.w === 1));
  assert.ok((leaky.data.items as { cn?: string }[]).every((item) => item.cn === undefined));
  const leakyJson = await file(ExportFormat.JSON, true);
  assert.deepEqual(leakyJson.data.recentWork.map((w: { label: string; title: string; asked: string; done: string }) => [w.label, w.title, w.asked, w.done]), [['6.1', '', '', '']]);
  for (const text of [leaky.text, leakyJson.text]) for (const word of ['/home/someone', 'make the queue work', 'importQueue']) assert.ok(!text.includes(word), word);
});

test('a question goes to the dedicated conversation, which is listed only for its repository, and the answer names a walkthrough', async () => {
  const { api, control, chats, agents, key } = open();
  const repositoryId = sample.saved.id;
  const graphId = control.state(repositoryId).graph!.id;
  await assert.rejects(api.askArchitecture({ repositoryId, text: '  ' }, key()), refuses(Code.InvalidArgument));
  await assert.rejects(api.askArchitecture({ repositoryId: sample.small.id, text: 'What is here?' }, key()), refuses(Code.FailedPrecondition));
  const asked = await api.askArchitecture({ repositoryId, graphId, text: 'What happens after I approve an import?' }, key());
  assert.deepEqual(asked, { $typeName: 'lgtm.v1.AskArchitectureResponse', chatId: 'architecture-chat-dockside', agentId: 'architecture-agent-dockside' });
  assert.equal(control.state(repositoryId).answers.length, 0);
  control.advance();
  const [answer] = (await stateOf(api, repositoryId)).answers;
  assert.deepEqual([answer!.walkthrough, answer!.chatId, answer!.graphId, answer!.unknownItems], [true, asked.chatId, graphId, []]);
  const steps = answer!.items.map((item) => item.itemId);
  // The walkthrough goes from the screen through the address of the server to the worker, in order.
  const order = ['f:web/src/screens/import-review.tsx', 'e:POST /api/imports/{id}/approve', sym('server/http/imports.go', 'handleApprove'), 't:imports', 't:import_jobs', sym('worker/loop.go', 'Run'), 't:products'].map((id) => steps.indexOf(id));
  assert.deepEqual(order, [...order].sort((a, b) => a - b));
  assert.ok(order.every((at) => at >= 0));
  assert.match(answer!.text, /1\. \*\*Import review screen\*\*/);
  // An answer has a short title and two or three questions to ask next, as Floorplan's answers do.
  assert.equal(answer!.title, 'Approving an import');
  assert.equal(answer!.followUps.length, 3);
  // The conversation is a global chat of the repository. The ordinary global list never holds it.
  assert.deepEqual((await chats.listChats({ scope: ChatScope.GLOBAL })).chats, []);
  assert.deepEqual((await chats.listChats({ scope: ChatScope.GLOBAL, architectureRepositoryId: sample.small.id })).chats, []);
  const [chat] = (await chats.listChats({ scope: ChatScope.GLOBAL, architectureRepositoryId: repositoryId })).chats;
  assert.deepEqual([chat!.id, chat!.agentId, chat!.scope, chat!.architectureRepositoryId, chat!.repositoryId], [asked.chatId, asked.agentId, ChatScope.GLOBAL, repositoryId, '']);
  const [thread] = await watch((signal) => agents.watchThread({ agentId: asked.agentId }, { signal }), () => true);
  const items = (thread!.change.value as { items: { content: { value: string } }[] }).items;
  assert.deepEqual([items.length, items[0]!.content.value], [2, 'What happens after I approve an import?']);
  // A question about items answers about those items, and a message typed in the conversation is a question too.
  await api.askArchitecture({ repositoryId, text: 'What is this?', itemIds: ['a:worker', 'a:gone'] }, key());
  await agents.sendMessage({ agentId: asked.agentId, text: 'Where do payments happen?' });
  control.advance();
  const answers = control.state(repositoryId).answers;
  assert.equal(answers.length, 3);
  assert.deepEqual(answers.map((one) => one.walkthrough), [false, false, true]);
  assert.deepEqual(answers.find((one) => one.items[0]?.itemId === 'a:worker')!.unknownItems, ['a:gone']);
  assert.ok(answers.some((one) => one.unknownItems.includes('server/payments')));
  // A repository without a conversation needs an account for its first question.
  await api.startArchitectureAnalysis({ repositoryId: sample.small.id, checkout: checkout(sample.small.id) }, key());
  control.advance(20);
  await assert.rejects(api.askArchitecture({ repositoryId: sample.small.id, text: 'How are notes found?' }, key()), refuses(Code.InvalidArgument));
  const small = await api.askArchitecture({ repositoryId: sample.small.id, text: 'How are notes found?', ...sample.account }, key());
  control.advance();
  assert.deepEqual([small.chatId, control.state(sample.small.id).answers[0]!.walkthrough], ['architecture-chat-fieldnotes', true]);
  assert.equal(control.state(repositoryId).answers.length, 3);
});

test('the source files of a checkout are listed and read, with each symbol on its line', async () => {
  const { files } = open();
  const ref = checkout(sample.saved.id);
  assert.deepEqual((await files.listFolder({ checkout: ref, path: '' })).entries.map((entry) => entry.name), ['adapters', 'api', 'legacy', 'ops', 'server', 'store', 'tests', 'web', 'worker']);
  assert.equal((await files.listFolder({ checkout: ref, path: 'adapters/formats' })).entries.length, 130);
  const read = await files.readFile({ checkout: ref, path: 'server/http/routes.go' });
  assert.match(new TextDecoder().decode(read.data).split('\n')[24]!, /POST \/api\/imports\/\{id\}\/approve/);
  await assert.rejects(files.readFile({ checkout: ref, path: 'nothing.go' }), refuses(Code.NotFound));
  assert.deepEqual((await files.listFolder({ checkout: checkout(sample.small.id), path: '' })).entries.map((entry) => entry.name), ['cmd', 'files', 'notes']);
});

test('a fixture file in the JSON form of the messages is served as the graph of its own repository', async () => {
  const reader = buildGraph(fieldnotesModel(), { ...meta, id: 'graph-from-a-file', repositoryId: 'elsewhere' });
  const board = (id: string) => toJson(ArchitectureBoardSchema, create(ArchitectureBoardSchema, reader.board(id, 0, [], [])!));
  const fixture: GraphFixture = {
    schema: 1,
    graph: toJson(ArchitectureGraphSchema, create(ArchitectureGraphSchema, reader.summary() as never)),
    boards: { sys: board(''), 'a:cli': [board('a:cli')] },
    items: { 'a:cli': toJson(ArchitectureItemSchema, create(ArchitectureItemSchema, reader.item('a:cli')!)) },
    connections: { 'a:cli': { 'a:files': toJson(GetArchitectureConnectionResponseSchema, create(GetArchitectureConnectionResponseSchema, reader.connection('a:cli', 'a:files', 0)!)) } },
  };
  const { api, control, key } = open({ stepMs: 0, fixture: JSON.parse(JSON.stringify(fixture)) });
  const state = await stateOf(api, sample.fixture.id);
  assert.deepEqual([state.graph!.id, state.graph!.repositoryId, state.graph!.title], ['graph-from-a-file', sample.fixture.id, 'Fieldnotes']);
  const system = (await api.getArchitectureBoard({ graphId: state.graph!.id })).board!;
  assert.deepEqual(ids(system.cards), ['a:cli', 'a:notes', 'a:files']);
  const placed = await api.getArchitectureBoard({ graphId: state.graph!.id, componentPaths: ['cmd/fieldnotes'] });
  assert.deepEqual(placed.board!.components[0]!.itemIds, ['a:cli']);
  assert.deepEqual(system.links.map((link) => [link.from, link.to, link.basis]), [['a:cli', 'a:files', Basis.OBSERVED], ['a:cli', 'a:notes', Basis.OBSERVED], ['a:notes', 'a:files', Basis.OBSERVED], ['a:files', 'a:notes', Basis.OBSERVED], ['a:files', 't:notes_dir', Basis.OBSERVED]]);
  assert.deepEqual(ids(system.uses), ['t:notes_dir']);
  const quiet = (await api.getArchitectureBoard({ graphId: state.graph!.id, hiddenKinds: [LinkKind.CALL] })).board!.links;
  assert.deepEqual([quiet.length, quiet.some((link) => link.parts.some((part) => part.kind === LinkKind.CALL))], [2, false]);
  assert.equal((await api.getArchitectureItem({ graphId: state.graph!.id, itemId: 'a:cli' })).item!.card!.label, 'Command line');
  // An item that the file leaves out is answered from the cards of the boards.
  assert.equal((await api.getArchitectureItem({ graphId: state.graph!.id, itemId: 'a:notes' })).item!.card!.label, 'Notes');
  assert.equal((await api.getArchitectureBoard({ graphId: state.graph!.id, itemId: 'a:notes' })).board!.cards.length, 0);
  assert.equal((await api.getArchitectureConnection({ graphId: state.graph!.id, from: 'a:cli', to: 'a:files' })).total, 1);
  assert.equal((await api.searchArchitecture({ graphId: state.graph!.id, query: 'command line' })).hits[0]!.card!.id, 'a:cli');
  assert.equal((await api.getArchitectureGraph({ repositoryId: sample.fixture.id })).graph!.flows[0]!.steps.length, 4);
  await api.saveArchitectureCorrection({ repositoryId: sample.fixture.id, correction: { kind: CorrectionKind.RENAME, itemId: 'a:cli', text: 'Typed commands' } }, key());
  assert.equal((await api.getArchitectureBoard({ graphId: state.graph!.id })).board!.cards[0]!.label, 'Typed commands');
  // A later job saves the boards of the file again under a new identifier.
  await api.startArchitectureAnalysis({ repositoryId: sample.fixture.id, checkout: checkout(sample.fixture.id), refresh: true }, key());
  control.advance(20);
  const next = control.state(sample.fixture.id).graph!;
  assert.notEqual(next.id, 'graph-from-a-file');
  assert.equal((await api.getArchitectureBoard({ graphId: next.id })).board!.graphId, next.id);
});

test('a focused board holds exactly the given items in order, and the connections among them', () => {
  const reader = graph();
  const walk = (reader.summary().screens as { path: string; walkthrough: { steps: { itemId: string }[] } }[])
    .find((screen) => screen.path === 'web/src/screens/import-review.tsx')!.walkthrough.steps.map((step) => step.itemId);
  const board = reader.focusedBoard([...walk, 'nowhere.go', walk[0]!, 'a:web'], [], [])!;
  assert.deepEqual(board.cards.map((one) => one.id), [...walk, 'a:web']);
  assert.deepEqual([board.usedBy, board.uses, board.pages], [[], [], 1]);
  const joined = new Set(board.links.map((link) => link.from + '>' + link.to));
  for (let i = 1; i < walk.length; i++) assert.ok(joined.has(walk[i - 1] + '>' + walk[i]) || joined.has(walk[i] + '>' + walk[i - 1]), `${walk[i - 1]} and ${walk[i]} are not joined`);
  assert.ok(board.links.every((link) => board.cards.some((one) => one.id === link.from) && board.cards.some((one) => one.id === link.to)));
  assert.equal(reader.focusedBoard(['nowhere.go'], [], []), undefined);
});

test('a screen walks from its first request to the code that answers and the data where it ends', () => {
  type Step = { itemId: string; basis: number; evidence: unknown[] };
  type Screen = { itemId: string; path: string; behind: string[]; walkthrough?: { origin: string; steps: Step[] } };
  const screens = graph().summary().screens as Screen[];
  assert.ok(screens.length > 0);
  for (const screen of screens) {
    assert.ok(screen.behind.length > 0 && screen.behind.length <= 40, `${screen.path}: ${screen.behind.length} items behind`);
    // The help screen is static: it draws pieces of the kit and makes no request, so only its components are behind it.
    if (screen.path === 'web/src/screens/help.tsx') {
      assert.equal(screen.walkthrough, undefined);
      assert.deepEqual(screen.behind, ['f:web/src/ui/layout/page.tsx', 'f:web/src/ui/layout/panel.tsx']);
      continue;
    }
    const walk = screen.walkthrough;
    assert.ok(walk, `${screen.path} has no walkthrough`);
    assert.equal(walk.origin, 'screen');
    assert.equal(walk.steps[0]!.itemId, screen.itemId);
    assert.ok(walk.steps.length >= 2, `${screen.path}: ${walk.steps.map((s) => s.itemId).join(' > ')}`);
    for (const step of walk.steps.slice(1)) {
      assert.ok(step.basis === Basis.INFERRED || step.evidence.length > 0, `${screen.path}: ${step.itemId} has no evidence`);
    }
  }
  // The import approval: the screen, the request that approves, the handler, and the table it writes.
  const review = screens.find((screen) => screen.path === 'web/src/screens/import-review.tsx')!;
  assert.deepEqual(review.walkthrough!.steps.map((s) => s.itemId), [
    'f:web/src/screens/import-review.tsx', 's:web/src/api/imports.ts#getImport', 'e:GET /api/imports/{id}', 's:server/http/imports.go#handleGetImport',
    's:store/imports.go#GetImport', 't:imports',
  ]);
});

test('a combined view shows saved graphs side by side with an inferred link between repositories, and starts nothing', async () => {
  const { api, control } = open();
  const before = (await stateOf(api, sample.saved.id)).graph!;
  const own = (await api.getArchitectureBoard({ graphId: before.id })).board!;
  const { system } = await api.getArchitectureSystem({ repositoryIds: [sample.saved.id, sample.notices.id, sample.small.id] });
  const [dockside, notices, fieldnotes] = system!.parts;
  assert.deepEqual([dockside!.name, dockside!.missing, notices!.name, notices!.missing], [sample.saved.name, false, sample.notices.name, false]);
  assert.deepEqual(ids(dockside!.board!.cards), ids(own.cards));
  assert.deepEqual(ids(notices!.board!.cards), ['a:api', 'a:mail']);
  // A repository without a saved graph is named as missing, and no analysis starts for it.
  assert.deepEqual([fieldnotes!.missing, fieldnotes!.board], [true, undefined]);
  assert.equal(control.jobs().length, 0);
  // The review screen of Dockside calls ListNotices through its copy of the contract, and only the Notices service handles it.
  // Approval in Dockside sends POST /notices, which only the Notices service answers.
  assert.equal(system!.links.length, 2);
  const call = system!.links[0]!, link = system!.links[1]!;
  assert.deepEqual([call.fromRepositoryId, call.from, call.toRepositoryId, call.to, call.basis, call.kind, call.label, call.connections],
    [sample.saved.id, 'a:web', sample.notices.id, 'a:api', Basis.INFERRED, LinkKind.RPC, 'NoticeService.ListNotices', 1]);
  assert.deepEqual(call.calls.map((one) => [one.path, one.endpoint, one.procedure, one.match]),
    [['web/src/api/imports.ts', 'e:rpc /notices.v1.NoticeService/ListNotices', '/notices.v1.NoticeService/ListNotices', 'exact']]);
  assert.deepEqual([link.fromRepositoryId, link.from, link.toRepositoryId, link.to, link.basis, link.kind, link.label, link.connections],
    [sample.saved.id, 'a:server', sample.notices.id, 'a:api', Basis.INFERRED, LinkKind.HTTP, 'POST /notices', 1]);
  assert.deepEqual(link.calls.map((one) => [one.path, one.endpoint, one.match]), [['server/imports/approve.go', 'e:POST /notices', 'exact']]);
  // Each repository's own graph is unchanged, and the request stays unanswered inside Dockside.
  const after = (await api.getArchitectureBoard({ graphId: before.id })).board!;
  assert.equal((await stateOf(api, sample.saved.id)).graph!.id, before.id);
  assert.deepEqual(after.links.map((one) => one.from + '>' + one.to), own.links.map((one) => one.from + '>' + one.to));
  await assert.rejects(api.getArchitectureSystem({ repositoryIds: [sample.saved.id] }), refuses(Code.InvalidArgument));
  await assert.rejects(api.getArchitectureSystem({ repositoryIds: [sample.saved.id, sample.saved.id] }), refuses(Code.InvalidArgument));
});

test('two chosen repositories and a third one each hold a file with the same path, which the search of each graph finds as its own', async () => {
  const { api, control } = open();
  control.saveSample(sample.fresh.id);
  const { system } = await api.getArchitectureSystem({ repositoryIds: [sample.saved.id, sample.notices.id] });
  const third = (await stateOf(api, sample.fresh.id)).graph!;
  const found = async (graphId: string) => (await api.searchArchitecture({ graphId, query: 'store/db.go' })).hits
    .filter((hit) => hit.card?.id === 'f:store/db.go').map((hit) => [hit.card!.id, hit.card!.label, hit.boardId]);
  // The combined view reads the newest saved graph of each chosen repository, and its search asks each of them alone.
  assert.deepEqual(await found(system!.parts[0]!.board!.graphId), [['f:store/db.go', 'Database connection', 'a:store']]);
  assert.deepEqual(await found(system!.parts[1]!.board!.graphId), [['f:store/db.go', 'Database connection', 'a:mail']]);
  // The third repository holds the same file in a saved graph of its own, which the combined view of the two never reads.
  assert.deepEqual(await found(third.id), [['f:store/db.go', 'Database connection', 'a:store']]);
  assert.ok(!system!.parts.some((part) => part.board?.graphId === third.id));
  assert.equal(control.jobs().length, 0);
});

test('a blueprint is planned from a specification, kept apart from the scanned map, changed and undone', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.saved.id;
  const scanned = (await stateOf(api, repositoryId)).graph!;
  const specification = '# Corner bakery\nSells bread online.\n\n## Shop website\n## Order service\n## Order records\n';
  const request = { repositoryId, checkout: checkout(repositoryId), ...sample.account, specification, specificationPath: 'docs/bakery.md' };
  await assert.rejects(api.startArchitectureBlueprint({ ...request, specification: '' }, key()), refuses(Code.InvalidArgument));
  await assert.rejects(api.startArchitectureBlueprint({ ...request, specification: '', specificationPath: '', change: 'Add a card payments part.' }, key()), refuses(Code.NotFound));
  assert.equal(control.jobs().length, 0);
  const first = await api.startArchitectureBlueprint(request, key('plan-1'));
  assert.deepEqual([first.alreadyRunning, first.job!.blueprint, first.job!.stage], [false, true, Stage.PLANNING]);
  control.advance(10);
  let state = await stateOf(api, repositoryId);
  assert.deepEqual([state.job!.state, state.job!.graphId], [JobState.SUCCEEDED, '']);
  // The scanned map stays the newest graph, and the blueprint is never in its history.
  assert.equal(state.graph!.id, scanned.id);
  assert.ok(!state.history.some((one) => one.id === state.blueprint!.graph!.id));
  assert.deepEqual([state.blueprint!.version, state.blueprint!.undoAvailable, state.blueprint!.specificationPath, state.blueprint!.graph!.blueprint, state.blueprint!.graph!.title],
    [1, false, 'docs/bakery.md', true, 'Corner bakery']);
  const board = (await api.getArchitectureBoard({ graphId: state.blueprint!.graph!.id })).board!;
  assert.deepEqual(board.cards.map((card) => card.label), ['Shop website', 'Order service', 'Order records']);
  assert.ok(board.cards.every((card) => card.planned) && board.focus!.planned);
  assert.ok((await api.getArchitectureBoard({ graphId: scanned.id })).board!.cards.every((card) => !card.planned));
  await assert.rejects(api.askArchitecture({ repositoryId, text: 'What is planned?', itemIds: [], graphId: state.blueprint!.graph!.id }, key()), refuses(Code.FailedPrecondition));
  await assert.rejects(api.undoArchitectureBlueprint({ repositoryId }, key()), refuses(Code.FailedPrecondition));

  await api.startArchitectureBlueprint({ repositoryId, checkout: checkout(repositoryId), ...sample.account, change: 'Add a card payments part.' }, key('plan-2'));
  control.advance(10);
  state = await stateOf(api, repositoryId);
  assert.deepEqual([state.blueprint!.version, state.blueprint!.undoAvailable, state.blueprint!.change], [2, true, 'Add a card payments part.']);
  assert.equal((await api.getArchitectureBoard({ graphId: state.blueprint!.graph!.id })).board!.cards.length, 4);
  const undone = (await api.undoArchitectureBlueprint({ repositoryId }, key())).blueprint!;
  assert.deepEqual([undone.version, undone.undoAvailable, (await api.getArchitectureBoard({ graphId: undone.graph!.id })).board!.cards.length], [1, false, 3]);
  assert.equal((await stateOf(api, repositoryId)).graph!.id, scanned.id);
});

test('a design review reads the newest blueprint, refuses a second job, and turns stale with a new version', async () => {
  const { api, control, key } = open();
  const repositoryId = sample.saved.id;
  const scanned = (await stateOf(api, repositoryId)).graph!;
  const specification = '# Corner bakery\nSells bread online.\n\n## Shop website\n## Order service\n### Card payments\n## Order records\n';
  const where = { repositoryId, checkout: checkout(repositoryId), ...sample.account };
  await assert.rejects(api.startArchitectureReview({ ...where, version: 0 }, key()), refuses(Code.NotFound));
  await api.startArchitectureBlueprint({ ...where, specification }, key('plan-1'));
  control.advance(10);
  const version1 = (await stateOf(api, repositoryId)).blueprint!;
  assert.equal(version1.review, undefined);
  await assert.rejects(api.startArchitectureReview({ ...where, version: 2 }, key()), refuses(Code.FailedPrecondition));

  const started = (await api.startArchitectureReview({ ...where, version: 1 }, key('review-1'))).job!;
  assert.deepEqual([started.review, started.blueprint, started.stage], [true, true, Stage.PLANNING]);
  // While the review runs, a second review is refused, and an analysis or a blueprint starts nothing.
  await assert.rejects(api.startArchitectureReview({ ...where, version: 1 }, key()), refuses(Code.FailedPrecondition));
  assert.equal((await api.startArchitectureBlueprint({ ...where, change: 'Add a café.' }, key())).alreadyRunning, true);
  await assert.rejects(api.undoArchitectureBlueprint({ repositoryId }, key()), refuses(Code.FailedPrecondition));
  control.advance(10);
  let state = await stateOf(api, repositoryId);
  assert.deepEqual([state.job!.state, state.job!.review, state.job!.graphId], [JobState.SUCCEEDED, true, '']);
  const review = state.blueprint!.review!;
  assert.deepEqual([review.version, review.blueprintId, review.stale, review.jobId], [1, version1.graph!.id, false, started.id]);
  assert.deepEqual(review.findings.map((one) => [one.kind, one.itemLabel, one.toItemLabel]), [
    [FindingKind.UNCLEAR_RESPONSIBILITY, 'Shop website', ''], [FindingKind.RISKY_DEPENDENCY, 'Shop website', 'Order service'], [FindingKind.MISSING_PART, 'Order records', ''],
    [FindingKind.OPEN_QUESTION, 'Card payments', ''],
  ]);
  // Each finding names a planned card of the reviewed version. A finding about a nested part names the card of the
  // part that encloses it on the system view.
  const cards = (await api.getArchitectureBoard({ graphId: version1.graph!.id })).board!.cards;
  const ids = cards.map((card) => card.id);
  assert.ok(review.findings.every((one) => ids.includes(one.withinItemIds[0] ?? one.itemId) && (!one.toItemId || ids.includes(one.toItemId))));
  const service = cards.find((card) => card.label === 'Order service')!;
  assert.deepEqual([service.children, review.findings[3]!.withinItemIds], [1, [service.id]]);
  // The review is kept apart from the scanned map.
  assert.equal(state.graph!.id, scanned.id);
  assert.ok(!state.history.some((one) => one.id === version1.graph!.id));

  await api.startArchitectureBlueprint({ ...where, change: 'Add a card payments part.' }, key('plan-2'));
  control.advance(10);
  state = await stateOf(api, repositoryId);
  assert.deepEqual([state.blueprint!.version, state.blueprint!.review!.version, state.blueprint!.review!.stale], [2, 1, true]);
  const undone = (await api.undoArchitectureBlueprint({ repositoryId }, key())).blueprint!;
  assert.deepEqual([undone.version, undone.review!.stale], [1, false]);
});

test('a combined view names the deployable part at each end of a link, and the part of a shared folder through its process', async () => {
  const { api, control } = open({ stepMs: 0, combined: true });
  const { system } = await api.getArchitectureSystem({ repositoryIds: [sample.storefront.id, sample.billing.id, sample.ledger.id, sample.small.id] });
  const [storefront, billing, ledger, fieldnotes] = system!.parts;
  assert.deepEqual(ids(billing!.board!.cards.filter((card) => card.kind === Kind.AREA)), ['a:api', 'a:worker', 'a:orders']);
  assert.deepEqual(ids(ledger!.board!.cards.filter((card) => card.kind === Kind.AREA)), ['a:worker']);
  // The interface wakes the worker: a link inside Billing between its own two parts, which the overview draws too.
  assert.ok(billing!.board!.links.some((one) => one.from === 'a:api' && one.to === 'a:worker'));
  assert.ok(storefront!.board && !storefront!.missing);
  assert.deepEqual([fieldnotes!.missing, fieldnotes!.board], [true, undefined]);
  // POST /orders of the website is answered in the shared folder internal/orders, whose file runs in the interface.
  // The link ends on the folder's card, and its part is the interface, not the worker.
  assert.equal(system!.links.length, 1);
  const link = system!.links[0]!;
  assert.deepEqual([link.fromRepositoryId, link.from, link.fromPart, link.toRepositoryId, link.to, link.toPart, link.label],
    [sample.storefront.id, 'a:web', 'a:web', sample.billing.id, 'a:orders', 'a:api', 'POST /orders']);
  assert.deepEqual(link.calls.map((one) => [one.path, one.endpoint]), [['web/src/api/orders.ts', 'e:POST /orders']]);
  // The saved flows that the page joins across that call: the website's flow ends in the file of the call, and the
  // interface's flow starts at the endpoint that the call reaches.
  const flows = async (part: typeof storefront) => (await api.getArchitectureGraph({ repositoryId: part!.repositoryId, graphId: part!.board!.graphId })).graph!.flows;
  const checkout = (await flows(storefront)).find((flow) => flow.id === 'checkout')!;
  assert.equal(checkout.steps.at(-1)!.itemId, 's:web/src/api/orders.ts#placeOrder');
  assert.equal((await flows(billing)).find((flow) => flow.id === 'store-order')!.steps[0]!.itemId, 'e:POST /orders');
  assert.equal(control.jobs().length, 0);
});

test('a combined view carries the stores, the hosts and the marked packages of each system view with their identity, which the website joins only on evidence', async () => {
  const { api, control } = open({ stepMs: 0, combined: true });
  const outside = async (ids: string[]) => (await api.getArchitectureSystem({ repositoryIds: ids })).system!.parts.map((part) => [part.repositoryId,
    (part.board?.uses ?? []).map((card) => [card.id, card.label, card.detailKind, card.service]),
    (part.board?.links ?? []).filter((link) => /^(t|x):/.test(link.to)).map((link) => link.from + '>' + link.to)]);
  // Storefront and Billing call the same host under two labels. Ledger calls another host with the label of Storefront's,
  // and holds a table with the label of Billing's table. Billing and Ledger import the same package, which the agent of
  // each marked as Text messages. Storefront imports another package marked with that name, and three unmarked ones, one
  // of them named like a well-known payment library. A repository without a saved graph carries nothing.
  assert.deepEqual(await outside([sample.storefront.id, sample.billing.id, sample.ledger.id, sample.small.id]), [
    [sample.storefront.id, [
      ['x:host:api.payments.example', 'Payments', 'host', false], ['x:npm:@acme/sms', 'Text messages', 'package', true],
      ['x:npm:lodash', 'lodash', 'package', false], ['x:npm:react', 'react', 'package', false], ['x:npm:stripe', 'stripe', 'package', false],
    ], ['a:web>x:host:api.payments.example', 'a:web>x:npm:@acme/sms', 'a:web>x:npm:lodash', 'a:web>x:npm:react', 'a:web>x:npm:stripe']],
    [sample.billing.id, [['t:orders', 'Orders', 'table', false], ['x:host:api.payments.example', 'Payment provider', 'host', false],
      ['x:go:github.com/acme/sms-go', 'Text messages', 'package', true]],
      ['a:orders>t:orders', 'a:worker>t:orders', 'a:api>x:host:api.payments.example', 'a:worker>x:go:github.com/acme/sms-go']],
    [sample.ledger.id, [['t:orders', 'Orders', 'table', false], ['x:host:payments.ledger.example', 'Payments', 'host', false],
      ['x:go:github.com/acme/sms-go', 'Text messages', 'package', true]],
      ['a:worker>t:orders', 'a:worker>x:host:payments.ledger.example', 'a:worker>x:go:github.com/acme/sms-go']],
    [sample.small.id, [], []],
  ]);
  // Without Billing, only Storefront calls the payment host.
  const fewer = await outside([sample.ledger.id, sample.storefront.id]);
  assert.deepEqual(fewer.flatMap(([, uses]) => (uses as string[][]).filter(([id]) => id === 'x:host:api.payments.example')).length, 1);
  assert.equal(control.jobs().length, 0);
});
