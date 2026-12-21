// The sample workspace of the Architecture page: everything that the website reads around
// ArchitectureService, so that the page can be opened against the mock server.
//
// The workspace has one client and four repositories:
// - `dockside` holds a saved graph of the made-up product in architecture-sample.ts from the start.
// - `dockside-new` has no graph. An analysis draws the same product.
// - `fieldnotes` has no graph. An analysis draws a small unrelated program.
// - `notices` holds a saved graph of a small service that answers the one request of Dockside that
//   Dockside itself does not answer, and handles the one remote procedure that Dockside calls through
//   its copy of the Notices contract, for the combined view of several repositories.
// A fixture file adds a fourth repository, `fixture`, which holds the graph of that file.
// The option `combined` adds three repositories with saved graphs for the deployable parts of a combined view, and for
// its flows across repositories: `storefront`, a website; `billing`, an interface for programs and a worker; and
// `ledger`, with a worker named like the one of `billing`.
//
// The workspace also answers what the page needs beside the graph: the clients, the repositories,
// the main checkout of each repository and its source files, the accounts of the agent, and the
// dedicated conversation of each repository with its agent and its thread. The source files are
// written from the model, so that the line of a piece of evidence shows that piece.
//
// `routes` is the whole server. serve.ts uses it when LGTM_MOCK_ARCHITECTURE is 1, and a browser
// test passes it to its own fixture server. This file uses no file, no network and no Node API.
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter } from '@connectrpc/connect';
import { AgentService, AgentState, MessageDelivery, MessageOrigin, ThreadItemKind } from '@lgtm/api/agents';
import { ArchitectureItemKind as Kind, ArchitectureLinkKind as LinkKind } from '@lgtm/api/architecture';
import { ChatScope, ChatService, ChatState } from '@lgtm/api/chats';
import { CheckoutKind, FileEntryKind, FileKind, FileService, ImportComplexity, ImportPart } from '@lgtm/api/checkouts';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { ProjectService } from '@lgtm/api/projects';
import { RequestService } from '@lgtm/api/requests';
import { SessionService } from '@lgtm/api/session';
import { SignInMachineState, SignInService } from '@lgtm/api/signins';
import { sampleArchitecture, type Account, type ArchitectureRepository } from './architecture.ts';
import type { GraphFixture } from './architecture-fixture.ts';
import type { GraphModel } from './architecture-graph.ts';
import { billingModel, docksideModel, fieldnotesModel, ledgerModel, noticesModel, storefrontModel } from './architecture-sample.ts';

export interface WorkspaceOptions {
  /** The milliseconds of one step of a job. 0 means that only `control.advance()` moves a job. */
  stepMs?: number;
  /** The parsed fixture file, when one is given. */
  fixture?: GraphFixture | undefined;
  /** True adds the repositories of a combined view with deployable parts: `storefront`, `billing` and `ledger`. */
  combined?: boolean | undefined;
}

/** The identifiers of the sample workspace, for tests and for the README. */
export const architectureSample = {
  client: { id: 'workbench', name: 'Workbench' },
  /** The repository that holds a saved graph from the start. */
  saved: { id: 'dockside', name: 'Dockside (saved graph)' },
  /** A repository without a graph, whose analysis draws the sample product. */
  fresh: { id: 'dockside-new', name: 'Dockside copy (no graph yet)' },
  /** A repository without a graph, whose analysis draws a small unrelated program. */
  small: { id: 'fieldnotes', name: 'Fieldnotes (no graph yet)' },
  /** A repository with a saved graph of a service that answers a request of `dockside`. */
  notices: { id: 'notices', name: 'Notices (saved graph)' },
  /** A website that sends POST /orders. It exists only with the option `combined`. */
  storefront: { id: 'storefront', name: 'Storefront' },
  /** An interface for programs that answers POST /orders, and a worker. It exists only with the option `combined`. */
  billing: { id: 'billing', name: 'Billing' },
  /** A worker named like the worker of `billing`. It exists only with the option `combined`. */
  ledger: { id: 'ledger', name: 'Ledger' },
  /** The repository of a fixture file. It exists only when a fixture is given. */
  fixture: { id: 'fixture', name: 'Fixture graph' },
  /** The account that the agent can use on the client. */
  account: { harness: 'claude', signInId: 'work-account', modelId: 'sonnet', effortId: 'high' },
} as const;

const COMMENT: Record<string, string> = { python: '#', shell: '#', sql: '--' };

/** Writes the made-up text of one source file, so that each symbol and each connection stands on its line. */
export function sourceText(model: GraphModel, path: string): string | undefined {
  const file = model.nodes.find((node) => node.kind === Kind.FILE && node.path === path);
  if (!file) return undefined;
  const mark = COMMENT[file.language ?? ''] ?? '//';
  const go = file.language === 'go';
  const lines = new Array<string>(Math.max(1, file.lines ?? 1)).fill('');
  const put = (line: number | undefined, text: string) => { if (line && line >= 1) { while (lines.length < line) lines.push(''); if (!lines[line - 1]) lines[line - 1] = text; } };
  lines[0] = `${mark} ${file.label}: ${file.summary}`;
  for (const node of model.nodes) {
    if (node.parent !== file.id) continue;
    if (node.kind === Kind.ENDPOINT) put(node.line, go ? `\trouter.Handle("${node.method} ${node.address}", handler) ${mark} ${node.summary}` : `${mark} ${node.method} ${node.address}`);
    else if (node.detailKind === 'type') put(node.line, go ? `type ${node.label} struct { ${mark} ${node.summary}` : `export interface ${node.label} { ${mark} ${node.summary}`);
    else if (node.detailKind === 'constant') put(node.line, `export const ${node.label} = { ${mark} ${node.summary}`);
    else put(node.line, go ? `func ${node.label}() { ${mark} ${node.summary}` : `export function ${node.label}() { ${mark} ${node.summary}`);
  }
  for (const edge of model.edges) {
    const from = model.nodes.find((node) => node.id === edge.from);
    if ((edge.path ?? from?.path) !== path || edge.inferred) continue;
    const to = model.nodes.find((node) => node.id === edge.to);
    const text = edge.kind === LinkKind.IMPORT ? (go ? `import "${to?.path}"` : `import '${to?.path}';`)
      : edge.kind === LinkKind.CALL ? `\t${to?.label}() ${mark} ${to?.summary ?? ''}`
      : edge.kind === LinkKind.HTTP ? `\treturn request('${to?.method}', '${to?.address}');`
      : `\t${mark} ${edge.label || 'uses'} ${to?.label ?? ''}`;
    put(edge.line, text);
  }
  return lines.join('\n') + '\n';
}

interface ThreadItem { number: bigint; turn: bigint; kind: ThreadItemKind; text: string; revision: bigint; at: number; owner: boolean }
interface Conversation { chatId: string; agentId: string; repositoryId: string; title: string; account: Account; state: AgentState; items: ThreadItem[]; revision: bigint; createdAt: number; watchers: Set<(item: ThreadItem) => void> }

/** Builds the sample workspace. `routes` is its whole server, and `architecture.control` holds the switches for tests. */
export function architectureWorkspace(options: WorkspaceOptions = {}) {
  const sample = architectureSample;
  const repositories: (ArchitectureRepository & { model?: () => GraphModel })[] = [
    { ...sample.saved, model: docksideModel, saved: true },
    { ...sample.fresh, model: docksideModel },
    { ...sample.small, model: fieldnotesModel },
    { ...sample.notices, model: noticesModel, saved: true },
    ...(options.combined ? [
      { ...sample.storefront, model: storefrontModel, saved: true },
      { ...sample.billing, model: billingModel, saved: true },
      { ...sample.ledger, model: ledgerModel, saved: true },
    ] : []),
    ...(options.fixture ? [{ ...sample.fixture, fixture: options.fixture }] : []),
  ].map((repository) => ({ ...repository, checkout: { place: { case: 'folderId', value: 'folder-' + repository.id } }, clientId: sample.client.id, clientName: sample.client.name }));
  const models = new Map<string, GraphModel>();
  const modelOf = (repositoryId: string): GraphModel | undefined => {
    const repository = repositories.find((one) => one.id === repositoryId);
    if (!repository?.model) return undefined;
    if (!models.has(repositoryId)) models.set(repositoryId, repository.model());
    return models.get(repositoryId);
  };

  // ---- the dedicated conversations, their agents and their threads ----
  const conversations = new Map<string, Conversation>();
  const agentWatchers = new Set<(conversation: Conversation) => void>();
  let position = 0n;
  const agentOf = (c: Conversation) => ({
    id: c.agentId, chatId: c.chatId, clientId: sample.client.id, harness: c.account.harness || sample.account.harness, name: 'Architecture', state: c.state,
    threadRevision: c.revision, signInId: c.account.signInId || sample.account.signInId, modelId: c.account.modelId || sample.account.modelId,
    effortId: c.account.effortId || sample.account.effortId, startedAt: timestampFromMs(c.createdAt), canResume: true,
  });
  const chatOf = (c: Conversation) => ({
    id: c.chatId, scope: ChatScope.GLOBAL, agentId: c.agentId, title: c.title, state: ChatState.OPEN, createdAt: timestampFromMs(c.createdAt),
    updatedAt: timestampFromMs(c.items.at(-1)?.at ?? c.createdAt), signInId: c.account.signInId || sample.account.signInId, clientId: sample.client.id,
    architectureRepositoryId: c.repositoryId,
  });
  const itemOf = (item: ThreadItem) => ({
    number: item.number, turn: item.turn, threadRevision: item.revision, beganAt: timestampFromMs(item.at), kind: item.kind,
    content: { case: 'text' as const, value: item.text },
    ...(item.owner && { origin: MessageOrigin.OWNER, delivery: MessageDelivery.BEGAN_TURN }),
  });
  const say = (agentId: string, from: 'person' | 'agent', text: string): ThreadItem | undefined => {
    const c = [...conversations.values()].find((one) => one.agentId === agentId);
    if (!c) return undefined;
    const number = BigInt(c.items.length + 1);
    const owner = from === 'person';
    const item: ThreadItem = { number, turn: owner ? number : c.items.findLast((one) => one.owner)?.number ?? number, kind: owner ? ThreadItemKind.USER : ThreadItemKind.AGENT, text, revision: ++c.revision, at: Date.now(), owner };
    c.items.push(item);
    c.state = owner ? AgentState.WORKING : AgentState.IDLE;
    for (const watcher of c.watchers) watcher(item);
    for (const watcher of agentWatchers) watcher(c);
    return item;
  };
  const open = (repositoryId: string, account: Account) => {
    let c = conversations.get(repositoryId);
    if (!c) {
      const name = repositories.find((one) => one.id === repositoryId)?.name ?? repositoryId;
      c = { chatId: 'architecture-chat-' + repositoryId, agentId: 'architecture-agent-' + repositoryId, repositoryId, title: 'Architecture of ' + name, account, state: AgentState.IDLE, items: [], revision: 1n, createdAt: Date.now(), watchers: new Set() };
      conversations.set(repositoryId, c);
      for (const watcher of agentWatchers) watcher(c);
    }
    return { chatId: c.chatId, agentId: c.agentId };
  };

  let offline = false;
  const clientWatchers = new Set<() => void>();
  const architecture = sampleArchitecture({
    repositories, ...(options.stepMs !== undefined && { stepMs: options.stepMs }), chat: { open, say: (agentId, from, text) => { say(agentId, from, text); } },
    onSwitch: (switches) => { if (switches.clientOffline !== offline) { offline = switches.clientOffline; for (const watcher of clientWatchers) watcher(); } },
  });
  // The saved graph of the sample came from a job with an agent, so its conversation exists already.
  architecture.adoptChat(sample.saved.id, open(sample.saved.id, { ...sample.account, clientId: sample.client.id }));

  const untilAborted = (signal: AbortSignal) => new Promise<void>((resolve) => { if (signal.aborted) resolve(); else signal.addEventListener('abort', () => resolve(), { once: true }); });
  // A watch that sends one first message and then one message for each change, until the caller ends it.
  async function* follow<T, F>(signal: AbortSignal, first: F, subscribe: (push: (value: T) => void) => () => void): AsyncGenerator<T | F> {
    const queue: T[] = [];
    let wake = () => {};
    const release = subscribe((value) => { queue.push(value); wake(); });
    const stop = () => wake();
    signal.addEventListener('abort', stop);
    try {
      yield first;
      while (!signal.aborted) {
        while (queue.length) yield queue.shift()!;
        await new Promise<void>((resolve) => { wake = resolve; if (queue.length || signal.aborted) resolve(); });
      }
    } finally {
      release();
      signal.removeEventListener('abort', stop);
    }
  }
  const client = () => ({ id: sample.client.id, name: sample.client.name, state: offline ? ClientState.OFFLINE : ClientState.ONLINE, agentLimit: 4, harnessesScanned: true,
    harnesses: [{ harness: 'claude', version: '2.4.1' }, { harness: 'codex' }], lastSeen: timestampFromMs(Date.now()) });
  const description = { signedIn: true, models: [
    { id: 'sonnet', label: 'Sonnet', efforts: [{ id: 'medium', label: 'Medium' }, { id: 'high', label: 'High' }] },
    { id: 'opus', label: 'Opus', efforts: [{ id: 'high', label: 'High' }] },
  ] };
  const accounts = [
    { id: sample.account.signInId, harness: 'claude', name: 'Maya Okafor (work)', enabled: true },
    { id: 'spare-account', harness: 'codex', name: 'Maya Okafor (spare)', enabled: true },
  ].map((account) => ({ ...account, machines: [{ clientId: sample.client.id, state: SignInMachineState.WORKS, preferred: true, description }] }));
  const repositoryOfFolder = (folderId: string | undefined) => repositories.find((one) => 'folder-' + one.id === folderId);
  const filesOf = (folderId: string | undefined): { model: GraphModel; paths: string[] } => {
    const repository = repositoryOfFolder(folderId);
    if (!repository) throw new ConnectError('The checkout is not known.', Code.NotFound);
    if (offline) throw new ConnectError('The machine is not connected.', Code.Unavailable);
    const model = modelOf(repository.id);
    return { model: model ?? fieldnotesModel(), paths: model ? model.nodes.filter((node) => node.kind === Kind.FILE).map((node) => node.path!) : [] };
  };

  const services = [ProjectService, AgentService, ChatService, SignInService, RequestService, FileService].map((service) => service.typeName).concat(architecture.service);
  const needSession = () => {};

  const routes = (router: ConnectRouter): void => {
    router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', version: '0.9.0-sample', contract: 1, signedIn: true, services }));
    router.rpc(ClientService.method.watchClients, (_, { signal }) => follow(signal,
      { change: { case: 'all' as const, value: { clients: [client()] } } },
      (push: (value: { change: { case: 'saved'; value: ReturnType<typeof client> } }) => void) => {
        const watcher = () => push({ change: { case: 'saved', value: client() } });
        clientWatchers.add(watcher);
        return () => clientWatchers.delete(watcher);
      }));
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: repositories.map((one) => ({
        id: one.id, name: one.name, mainBranch: 'main', folders: [{ id: 'folder-' + one.id, clientId: sample.client.id, resolvedPath: '/sample/' + one.id }],
      })) } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [] } } };
      await untilAborted(signal);
    });
    router.rpc(SignInService.method.watchSignIns, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { signIns: accounts } } };
      await untilAborted(signal);
    });
    router.rpc(RequestService.method.watchRequests, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { requests: [] } } };
      await untilAborted(signal);
    });
    router.rpc(RequestService.method.watchPermissionSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { settings: [] } } };
      await untilAborted(signal);
    });

    // ---- the agents of the conversations and their threads ----
    router.rpc(AgentService.method.watchAgents, (_, { signal }) => follow(signal,
      { change: { case: 'all' as const, value: { agents: [...conversations.values()].map(agentOf) } }, position: { value: position } },
      (push: (value: { change: { case: 'saved'; value: ReturnType<typeof agentOf> }; position: { value: bigint } }) => void) => {
        const watcher = (c: Conversation) => push({ change: { case: 'saved', value: agentOf(c) }, position: { value: ++position } });
        agentWatchers.add(watcher);
        return () => agentWatchers.delete(watcher);
      }));
    router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { choices: accounts.map((account) => ({
        id: account.harness, clientId: sample.client.id, harness: account.harness, signInId: account.id, result: { case: 'description' as const, value: description },
      })) } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchThread, ({ agentId }, { signal }) => {
      const c = [...conversations.values()].find((one) => one.agentId === agentId);
      if (!c) throw new ConnectError(`No agent has the id "${agentId}".`, Code.NotFound);
      return follow(signal,
        { change: { case: 'all' as const, value: { threadRevision: c.revision, items: c.items.map(itemOf) } }, position: { value: position } },
        (push: (value: { change: { case: 'saved'; value: ReturnType<typeof itemOf> }; position: { value: bigint } }) => void) => {
          const watcher = (item: ThreadItem) => push({ change: { case: 'saved', value: itemOf(item) }, position: { value: ++position } });
          c.watchers.add(watcher);
          return () => c.watchers.delete(watcher);
        });
    });
    // A message that the person types in the conversation is a question about the graph too.
    router.rpc(AgentService.method.sendMessage, ({ agentId, text }) => {
      const item = say(agentId, 'person', text);
      if (!item) throw new ConnectError(`No agent has the id "${agentId}".`, Code.NotFound);
      architecture.followUp(agentId, text);
      return { turn: item.turn, item: item.number };
    });
    // A global list without a repository leaves every Architecture conversation out.
    router.rpc(ChatService.method.listChats, (request) => {
      if (request.scope !== ChatScope.GLOBAL || !request.architectureRepositoryId) return { chats: [] };
      const c = conversations.get(request.architectureRepositoryId);
      return { chats: c ? [chatOf(c)] : [] };
    });

    // ---- the main checkout of each repository and its source files ----
    router.rpc(FileService.method.listCheckouts, (request) => {
      const repository = repositories.find((one) => one.id === request.repositoryId);
      return { checkouts: repository ? [{
        ref: { place: { case: 'folderId' as const, value: 'folder-' + repository.id } }, label: 'main', kind: CheckoutKind.MAIN, branch: 'main',
        clientId: sample.client.id, clientName: sample.client.name, readOnly: true, online: !offline,
      }] : [] };
    });
    router.rpc(FileService.method.listFolder, ({ checkout, path }) => {
      const { model, paths } = filesOf(checkout?.place.value);
      const prefix = path ? path + '/' : '';
      const entries = new Map<string, { name: string; kind: FileEntryKind; size: bigint }>();
      for (const file of paths) {
        if (!file.startsWith(prefix)) continue;
        const rest = file.slice(prefix.length), cut = rest.indexOf('/');
        const name = cut < 0 ? rest : rest.slice(0, cut);
        if (!entries.has(name)) entries.set(name, cut < 0 ? { name, kind: FileEntryKind.FILE, size: BigInt(sourceText(model, file)!.length) } : { name, kind: FileEntryKind.FOLDER, size: 0n });
      }
      return { entries: [...entries.values()].sort((a, b) => (a.kind === b.kind ? a.name.localeCompare(b.name) : a.kind === FileEntryKind.FOLDER ? -1 : 1)) };
    });
    router.rpc(FileService.method.searchFiles, ({ checkout, query }) => ({ paths: filesOf(checkout?.place.value).paths.filter((path) => path.toLowerCase().includes(query.toLowerCase())).slice(0, 200) }));
    router.rpc(FileService.method.readFile, async ({ checkout, path, offset }) => {
      const text = sourceText(filesOf(checkout?.place.value).model, path);
      if (text === undefined || !filesOf(checkout?.place.value).paths.includes(path)) throw new ConnectError('The file does not exist.', Code.NotFound);
      const all = new TextEncoder().encode(text);
      const data = all.slice(Number(offset), Number(offset) + 1024 * 1024);
      return {
        details: { size: BigInt(all.length), mediaType: 'text/plain; charset=utf-8', kind: FileKind.TEXT, sha256: new Uint8Array(await crypto.subtle.digest('SHA-256', all)), readOnly: true, modifiedAt: timestampFromMs(Date.now()) },
        data, more: Number(offset) + data.length < all.length,
      };
    });
    // The repository page reads the saved setup of a checkout for its own panel. The sample has none.
    router.rpc(FileService.method.repositorySetup, ({ checkout }) => {
      const files = filesOf(checkout?.place.value).paths.length;
      return { inventory: { branch: 'main', files, ...sampleImportScan(files) } };
    });
    router.rpc(FileService.method.watchFileLabels, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { paths: [] } } };
      await untilAborted(signal);
    });

    architecture.register(router, needSession);
  };

  return { routes, architecture, control: architecture.control, sample, services, sourceOf: (repositoryId: string, path: string) => { const model = modelOf(repositoryId); return model && sourceText(model, path); } };
}
export type ArchitectureWorkspace = ReturnType<typeof architectureWorkspace>;

/** The scale of the real estimator: the high end of a range in minutes gives a score from 1 to 5. */
const scoreOf = (high: number): ImportComplexity =>
  high <= 10 ? ImportComplexity.TRIVIAL : high <= 30 ? ImportComplexity.SMALL : high <= 90 ? ImportComplexity.MODERATE : high <= 240 ? ImportComplexity.LARGE : ImportComplexity.VERY_LARGE;

/** Sample counts and time estimates for the import wizard, with the rates of the real estimator (2026-12-20). */
function sampleImportScan(files: number) {
  const part = (kind: ImportPart, count: number, low: number, high: number, component = '') =>
    ({ part: kind, component, count, minutesLow: low, minutesHigh: high, complexity: scoreOf(high) });
  const tests = Math.round(files * 0.9), screens = Math.max(4, Math.round(files / 60));
  return {
    tests, screenFiles: screens,
    components: [{ name: 'src/server', files: Math.round(files * 0.6), tests: Math.round(tests * 0.8) }, { name: 'src/frontend', files: Math.round(files * 0.4), tests: tests - Math.round(tests * 0.8), screens }],
    estimates: [
      part(ImportPart.DISCOVERY, files, Math.max(1, Math.ceil(files / 1000)), Math.max(2, Math.ceil(3 * files / 1000))),
      part(ImportPart.GUIDE, 0, 60, 100),
      part(ImportPart.WORKSPACE, 0, 5, 20),
      part(ImportPart.TESTS, Math.round(tests * 0.8), Math.max(1, Math.ceil(0.02 * tests * 0.8)), Math.max(1, Math.ceil(0.05 * tests * 0.8)), 'src/server'),
      part(ImportPart.TESTS, tests - Math.round(tests * 0.8), 1, Math.max(1, Math.ceil(0.05 * (tests - Math.round(tests * 0.8)))), 'src/frontend'),
      part(ImportPart.INTERFACE, screens, 3 * screens, 8 * screens, 'src/frontend'),
    ],
  };
}
