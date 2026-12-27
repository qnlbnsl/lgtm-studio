// The Architecture page, drawn in a page environment against a client object that the test controls.
// The drawing components of the board are replaced by stand-ins that keep their props, so each test reads what the
// page asked the board to show.
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  ArchitectureBasis, ArchitectureCorrectionKind, ArchitectureFailureKind, ArchitectureFlowSchema, ArchitectureJobStage, ArchitectureJobState, ArchitectureLinkKind, ArchitectureStateSchema,
  CancelArchitectureAnalysisResponseSchema, EstimateArchitectureAnalysisResponseSchema, GetArchitectureBoardResponseSchema, GetArchitectureGraphResponseSchema,
  GetArchitectureItemResponseSchema, SearchArchitectureResponseSchema, StartArchitectureAnalysisResponseSchema, WatchArchitectureResponseSchema,
  type WatchArchitectureResponse,
} from '@lgtm/api/architecture';
import { h, render } from 'preact';
import { emptyState } from '../src/data';
import { store } from '../src/lib';
import { useAccount } from '../src/screens/architecture/account';
import type { BoardViewProps, ItemPanelProps } from '../src/screens/architecture/board/types';
import { linkKey } from '../src/screens/architecture/board/types';
import { MapTab } from '../src/screens/map';
import { architectureReturn } from '../src/server/architecture';
import * as sync from '../src/server/sync';
import type { State } from '../src/types';

const seen = vi.hoisted(() => ({ view: undefined as unknown, item: undefined as unknown }));

vi.mock('../src/screens/architecture/board', async () => {
  const preact = await import('preact');
  const types = await import('../src/screens/architecture/board/types');
  return {
    linkKey: types.linkKey,
    BoardView: (props: BoardViewProps) => {
      seen.view = props;
      return preact.h('div', { 'data-board': props.board?.focus?.id ?? '' }, props.head, props.toolbar, props.dock, props.empty);
    },
    BoardShell: ({ children, panel }: { children: unknown; panel?: unknown }) => preact.h('div', null, children as never, panel as never),
    ItemPanel: (props: ItemPanelProps) => { seen.item = props; return preact.h('aside', { 'data-item': props.item?.card?.id ?? '' }); },
    ConnectionPanel: () => preact.h('aside', { 'data-connection': '' }),
    SearchBox: () => null,
    FilterMenu: () => null,
  };
});
vi.mock('../src/screens/scoped-chat', async () => {
  const preact = await import('preact');
  return { ChatConversation: ({ chat }: { chat: { id: string } }) => preact.h('div', { 'data-chat': chat.id }) };
});
vi.mock('../src/screens/architecture/account', async (original) => ({
  ...await original<typeof import('../src/screens/architecture/account')>(), useAccount: vi.fn(),
}));

// Preact schedules its effects with a timer. The last one runs before the page environment is torn down.
afterAll(() => new Promise((done) => setTimeout(done, 60)));

const folder = (id: string) => ({ place: { case: 'folderId' as const, value: id } });
const HOME = '#/r/repo/design/architecture';
const account = { harness: 'claude', signInId: 'account-1', modelId: '', effortId: '' };
type StateInit = Parameters<typeof create<typeof ArchitectureStateSchema>>[1];

/** A watch that the test feeds. Each frame reaches the page as the server would send it. */
function feed() {
  const queue: WatchArchitectureResponse[] = [];
  let wake: (() => void) | undefined;
  return {
    all(state: StateInit) {
      queue.push(create(WatchArchitectureResponseSchema, { change: { case: 'all', value: { states: [{ repositoryId: 'repo', ...state }] } } }));
      wake?.();
    },
    saved(state: StateInit) {
      queue.push(create(WatchArchitectureResponseSchema, { change: { case: 'saved', value: { repositoryId: 'repo', ...state } } }));
      wake?.();
    },
    async *stream(signal: AbortSignal): AsyncGenerator<WatchArchitectureResponse> {
      while (!signal.aborted) {
        while (queue.length) yield queue.shift()!;
        await new Promise<void>((done) => { wake = done; signal.addEventListener('abort', () => done(), { once: true }); });
      }
    },
  };
}

const info = (id: string, extra: Record<string, unknown> = {}) => ({
  id, repositoryId: 'repo', rootId: 'sys', title: 'Shop', checkout: folder('main'), runnerId: 'runner-1', runnerName: 'Laptop',
  revision: '0123456789abcdef', branch: 'main', agentReviewed: true, ...extra,
});
const fresh = { checked: true, runnerOnline: true };

// The sample graph: the system holds the website, the server and one store. The website holds one folder and one file.
const LABELS: Record<string, string> = {
  sys: 'Shop', 'a:web': 'Website', 'a:server': 'Server', 't:orders': 'Orders table', 'd:web/ui': 'Screens', 'f:web/page.ts': 'page.ts', 'f:server/api.go': 'api.go',
};
const PARENT: Record<string, string> = { 'a:web': 'sys', 'a:server': 'sys', 't:orders': 'sys', 'd:web/ui': 'a:web', 'f:web/page.ts': 'a:web', 'f:server/api.go': 'a:server' };
const card = (id: string) => ({ id, label: LABELS[id] ?? id });
function crumbs(id: string) {
  const trail: { id: string; label: string }[] = [];
  for (let at: string | undefined = id; at; at = PARENT[at]) trail.unshift(card(at));
  return trail;
}
const children = (id: string) => Object.keys(PARENT).filter((child) => PARENT[child] === id).map(card);

const flow = {
  id: 'approve', title: 'Approve an order', origin: 'agent', steps: [
    { itemId: 'f:web/page.ts', label: 'page.ts', process: 'website', note: 'The screen sends the approval.' },
    { itemId: 'f:server/api.go', label: 'api.go', process: 'server', basis: ArchitectureBasis.OBSERVED, linkKind: ArchitectureLinkKind.RPC, crossesProcess: true,
      evidence: [{ path: 'src/server/api.go', line: 42 }] },
    { itemId: 't:orders', label: 'Orders table', basis: ArchitectureBasis.INFERRED, linkKind: ArchitectureLinkKind.STORE_WRITE },
  ],
};

describe('the Architecture page', () => {
  let root: HTMLDivElement;
  let watch: ReturnType<typeof feed>;
  /** The identifiers that the graph of the moment does not hold. */
  let gone: Set<string>;
  let architecture: ReturnType<typeof client>;
  let files: { listCheckouts: ReturnType<typeof vi.fn>; repositorySetup: ReturnType<typeof vi.fn> };

  function client() {
    return {
      watchArchitecture: vi.fn((_request: { repositoryId: string }, options: { signal: AbortSignal }) => watch.stream(options.signal)),
      startArchitectureAnalysis: vi.fn(async (_request: Record<string, unknown>, _options: { headers: Record<string, string> }) =>
        create(StartArchitectureAnalysisResponseSchema, { job: { id: 'job-1', state: ArchitectureJobState.RUNNING, stage: ArchitectureJobStage.SCANNING } })),
      cancelArchitectureAnalysis: vi.fn(async (_request: { jobId: string }) => create(CancelArchitectureAnalysisResponseSchema, { job: { id: 'job-1', state: ArchitectureJobState.CANCELLED } })),
      estimateArchitectureAnalysis: vi.fn(async (_request: Record<string, unknown>) => create(EstimateArchitectureAnalysisResponseSchema, { estimate: { files: 1200, bytes: 4_000_000n, revision: 'abcdef0123456789' } })),
      getArchitectureGraph: vi.fn(async (request: { graphId: string }) => create(GetArchitectureGraphResponseSchema, {
        graph: { info: info(request.graphId), flows: [flow], tour: [{ itemId: 'a:web', title: 'The website', note: 'Every request starts here.' }, { itemId: 'a:server', title: 'The server', note: 'It keeps the state.' }] },
      })),
      getArchitectureBoard: vi.fn(async (request: { graphId: string; itemId: string; page: number }) => {
        const id = request.itemId || 'sys';
        if (gone.has(id) || !LABELS[id]) throw new ConnectError('The graph has no such item.', Code.NotFound);
        return create(GetArchitectureBoardResponseSchema, { board: { graphId: request.graphId, focus: card(id), breadcrumbs: crumbs(id), cards: children(id), page: request.page, pages: 1 } });
      }),
      getArchitectureItem: vi.fn(async (request: { itemId: string }) => {
        if (gone.has(request.itemId) || !LABELS[request.itemId]) throw new ConnectError('The graph has no such item.', Code.NotFound);
        return create(GetArchitectureItemResponseSchema, { item: { card: card(request.itemId), breadcrumbs: crumbs(request.itemId) } });
      }),
      getArchitectureConnection: vi.fn(), searchArchitecture: vi.fn(), traceArchitecturePath: vi.fn(), askArchitecture: vi.fn(),
      saveArchitectureCorrection: vi.fn(), removeArchitectureCorrection: vi.fn(), exportArchitecture: vi.fn(),
    };
  }

  const view = () => seen.view as BoardViewProps;
  const text = () => root.textContent ?? '';
  function button(label: string): HTMLButtonElement {
    const found = [...root.querySelectorAll<HTMLButtonElement>('button')].find((el) => el.textContent?.trim() === label || el.getAttribute('aria-label') === label);
    if (!found) throw new Error('No button ' + label);
    return found;
  }
  const shown = (wanted: string) => vi.waitFor(() => expect(text()).toContain(wanted));
  const boardShown = (id: string, graphId = 'g1') => vi.waitFor(() => {
    expect(view()?.board?.focus?.id).toBe(id);
    expect(view().board?.graphId).toBe(graphId);
    expect(view().busy).toBe(false);
  });
  const place = () => new URLSearchParams(location.hash.split('?')[1] ?? '');

  async function open(address = HOME) {
    location.hash = address;
    await vi.waitFor(() => expect(location.hash).toBe(address));
    render(h(MapTab, { s: store.state, project: { id: 'repository:repo', name: 'Repo', repo: 'repo' } as never }), root);
    await vi.waitFor(() => expect(architecture.watchArchitecture).toHaveBeenCalled());
  }
  const otherCalls = () => Object.entries(architecture).filter(([name]) => name !== 'watchArchitecture').reduce((n, [, call]) => n + call.mock.calls.length, 0);

  beforeEach(() => {
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
    // The person has seen the tour of the repository, so it does not start on its own.
    localStorage.setItem('lgtm-mock:architecture.toured', JSON.stringify(['repo']));
    store.state = { ...emptyState(), ui: { ...emptyState().ui, focus: false } } as State;
    watch = feed();
    gone = new Set();
    architecture = client();
    files = {
      listCheckouts: vi.fn(async () => ({ checkouts: [
        { ref: folder('main'), label: 'shop', branch: 'main', runnerId: 'runner-1', runnerName: 'Laptop', online: true },
        { ref: folder('old'), label: 'shop-old', branch: 'release', runnerId: 'runner-2', runnerName: 'Tower', online: false },
        { ref: { place: { case: 'agentId', value: 'agent-1' } }, label: 'agent copy', runnerId: 'runner-1', runnerName: 'Laptop', online: true },
      ] })),
      repositorySetup: vi.fn(),
    };
    const scope = { clients: { architecture, files, chats: { listChats: vi.fn(async () => ({ chats: [] })) } }, url: 'https://studio.example', signal: new AbortController().signal, isCurrent: () => true };
    vi.spyOn(sync, 'captureSession').mockReturnValue(scope as unknown as sync.SessionScope);
    vi.mocked(useAccount).mockImplementation((_s, _scope, _runnerId, _runnerName, on) => ({
      choice: account, valid: on, problem: '', needsAccount: false, harnesses: [{ id: 'claude', label: 'Claude Code' }], accounts: [{ id: 'account-1', label: 'Work' }],
      models: [], efforts: [], pick() {},
    }));
    seen.view = undefined; seen.item = undefined;
    root = document.createElement('div');
    document.body.append(root);
  });
  afterEach(async () => {
    render(null, root);
    root.remove();
    location.hash = '';
    await new Promise((done) => setTimeout(done, 0));
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    vi.resetAllMocks();
  });

  it('only follows the saved state when it opens', async () => {
    await open();
    await shown('Looking for a saved graph');
    await new Promise((done) => setTimeout(done, 80));
    expect(architecture.watchArchitecture).toHaveBeenCalledTimes(1);
    expect(architecture.watchArchitecture.mock.calls[0]![0]).toEqual({ repositoryId: 'repo' });
    expect(otherCalls()).toBe(0);
    expect(files.repositorySetup).not.toHaveBeenCalled();
    expect(files.listCheckouts).not.toHaveBeenCalled();
  });

  it('offers a first analysis when there is no graph, and starts only on Start, with the chosen values and a request key', async () => {
    await open();
    watch.all({});
    await shown('Draw the Architecture of this repository');
    await shown('shop · main');
    // Only saved folders are offered, and an offline runner is named.
    expect(text()).toContain('On Tower, which is offline');
    expect(text()).not.toContain('agent copy');
    expect(button('Start the analysis').disabled).toBe(true);
    expect(text()).toContain('Choose a checkout first.');
    expect(architecture.estimateArchitectureAnalysis).not.toHaveBeenCalled();

    const radios = root.querySelectorAll<HTMLInputElement>('input[name="arch-checkout"]');
    expect([...radios].some((radio) => radio.checked)).toBe(false);
    radios[1]!.click();
    await shown('Tower is offline. Connect that runner, and then start the analysis.');
    expect(button('Start the analysis').disabled).toBe(true);
    expect(architecture.estimateArchitectureAnalysis).not.toHaveBeenCalled();

    radios[0]!.click();
    await shown('1200 files');
    expect(architecture.estimateArchitectureAnalysis).toHaveBeenCalledTimes(1);
    expect(architecture.estimateArchitectureAnalysis.mock.calls[0]![0]).toEqual({ repositoryId: 'repo', checkout: expect.objectContaining(folder('main')) });
    expect(architecture.startArchitectureAnalysis).not.toHaveBeenCalled();
    await vi.waitFor(() => expect(button('Start the analysis').disabled).toBe(false));
    button('Start the analysis').click();
    await shown('Analysing the repository');
    expect(architecture.startArchitectureAnalysis).toHaveBeenCalledTimes(1);
    const [request, options] = architecture.startArchitectureAnalysis.mock.calls[0]!;
    expect(request).toEqual({ repositoryId: 'repo', checkout: expect.objectContaining(folder('main')), useAgent: true, refresh: false, ...account, retry: false });
    expect(options.headers['Lgtm-Request-Key']).toMatch(/^[0-9a-f]{32}$/);
    // The job that the answer named is shown, and the start panel is gone with its Start button.
    expect(root.querySelector('form.arch-start')).toBeNull();
    expect(files.repositorySetup).not.toHaveBeenCalled();
  });

  it('starts a scan without an agent when the person chooses that, and names no account', async () => {
    await open();
    watch.all({});
    await shown('shop · main');
    root.querySelectorAll<HTMLInputElement>('input[name="arch-checkout"]')[0]!.click();
    await shown('Draw from the scan alone');
    root.querySelectorAll<HTMLInputElement>('input[name="arch-agent"]')[1]!.click();
    await vi.waitFor(() => expect(button('Start the scan').disabled).toBe(false));
    expect(text()).toContain('No agent');
    button('Start the scan').click();
    await vi.waitFor(() => expect(architecture.startArchitectureAnalysis).toHaveBeenCalledTimes(1));
    expect(architecture.startArchitectureAnalysis.mock.calls[0]![0]).toMatchObject({ useAgent: false, refresh: false, harness: '', signInId: '', modelId: '', effortId: '' });
  });

  it('shows a running job with its progress, and offers Cancel and no Start', async () => {
    await open();
    watch.all({ job: {
      id: 'job-7', state: ArchitectureJobState.RUNNING, stage: ArchitectureJobStage.SCANNING, activity: 'src/web', filesDone: 40, filesTotal: 100, filesReused: 12,
      useAgent: true, tokens: 12_400n, priced: false, runnerName: 'Laptop',
    } });
    await shown('The runner is reading the checkout');
    expect(text()).toContain('src/web');
    expect(text()).toContain('40 of 100 files');
    expect(text()).toContain('12 files reused');
    expect(text()).toContain('12K tokens, not priced');
    const bar = root.querySelector('[role="progressbar"]')!;
    expect(bar.getAttribute('aria-valuenow')).toBe('40');
    expect(bar.getAttribute('aria-valuemax')).toBe('100');
    expect(root.querySelector('form.arch-start')).toBeNull();
    expect(files.listCheckouts).not.toHaveBeenCalled();
    watch.saved({ job: { id: 'job-7', state: ArchitectureJobState.RUNNING, stage: ArchitectureJobStage.PLANNING, useAgent: true, tokens: 2_500_000n, priced: true, estimatedUsdMicros: 3_400_000n } });
    await shown('The agent is naming the parts');
    expect(text()).toContain('2.5M tokens, about $3');
    button('Cancel').click();
    await shown('You cancelled this analysis. Nothing was saved from it.');
    expect(architecture.cancelArchitectureAnalysis.mock.calls[0]![0]).toEqual({ jobId: 'job-7' });
    expect(architecture.startArchitectureAnalysis).not.toHaveBeenCalled();
  });

  it('shows the job that was already running, and says that nothing new started', async () => {
    architecture.startArchitectureAnalysis.mockResolvedValue(create(StartArchitectureAnalysisResponseSchema, {
      alreadyRunning: true, job: { id: 'job-3', state: ArchitectureJobState.RUNNING, stage: ArchitectureJobStage.TRANSFERRING, filesDone: 100, filesTotal: 100 },
    }));
    await open();
    watch.all({});
    await shown('shop · main');
    root.querySelectorAll<HTMLInputElement>('input[name="arch-checkout"]')[0]!.click();
    await vi.waitFor(() => expect(button('Start the analysis').disabled).toBe(false));
    button('Start the analysis').click();
    await shown('An analysis of this repository was already running. This is that job, and nothing new was started.');
    expect(text()).toContain('The server is receiving the scan');
    expect(architecture.startArchitectureAnalysis).toHaveBeenCalledTimes(1);
  });

  it('says why a job failed, and retries with the same choices', async () => {
    await open();
    watch.all({ job: {
      id: 'job-2', state: ArchitectureJobState.FAILED, failure: ArchitectureFailureKind.AGENT, failureSentence: 'The turn ended without a plan.',
      checkout: folder('main'), useAgent: true, harness: 'codex', signInId: 'account-9', modelId: 'model-x', effortId: 'high',
    } });
    await shown('The analysis failed');
    expect(text()).toContain('The Architecture agent did not finish its answer. The turn ended without a plan.');
    expect(text()).toContain('Retry uses the same checkout and the same account.');
    expect(architecture.startArchitectureAnalysis).not.toHaveBeenCalled();
    button('Retry').click();
    await shown('Analysing the repository');
    expect(architecture.startArchitectureAnalysis.mock.calls[0]![0]).toEqual({
      repositoryId: 'repo', checkout: expect.objectContaining(folder('main')), useAgent: true, refresh: false, harness: 'codex', signInId: 'account-9', modelId: 'model-x', effortId: 'high', retry: false,
    });
  });

  it('keeps a failed Start as a sentence and lets the person start again', async () => {
    architecture.startArchitectureAnalysis.mockRejectedValueOnce(new ConnectError('The runner is offline.', Code.FailedPrecondition));
    await open();
    watch.all({});
    await shown('shop · main');
    root.querySelectorAll<HTMLInputElement>('input[name="arch-checkout"]')[0]!.click();
    await vi.waitFor(() => expect(button('Start the analysis').disabled).toBe(false));
    button('Start the analysis').click();
    await shown('The runner is offline.');
    await vi.waitFor(() => expect(button('Start the analysis').disabled).toBe(false));
  });

  it('asks for the lists once and for the board of the address', async () => {
    await open(HOME + '?at=a%3Aweb&pg=1');
    watch.all({ graph: info('g1'), freshness: fresh });
    await boardShown('a:web');
    expect(architecture.getArchitectureBoard).toHaveBeenCalledTimes(1);
    expect(architecture.getArchitectureBoard.mock.calls[0]![0]).toEqual({ graphId: 'g1', itemId: 'a:web', page: 1, hiddenKinds: [], hiddenStatuses: [] });
    expect(architecture.getArchitectureGraph).toHaveBeenCalledTimes(1);
    expect(architecture.getArchitectureGraph.mock.calls[0]![0]).toEqual({ repositoryId: 'repo', graphId: 'g1' });
    expect(architecture.startArchitectureAnalysis).not.toHaveBeenCalled();
    expect(architecture.estimateArchitectureAnalysis).not.toHaveBeenCalled();
    expect(files.repositorySetup).not.toHaveBeenCalled();
    // Opening a card changes the address, and the board of the new address is read.
    view().onOpen('d:web/ui');
    await boardShown('d:web/ui');
    expect(place().get('at')).toBe('d:web/ui');
    // A second state with the same graph asks for nothing again.
    const calls = architecture.getArchitectureBoard.mock.calls.length;
    watch.saved({ graph: info('g1'), freshness: fresh });
    await new Promise((done) => setTimeout(done, 60));
    expect(architecture.getArchitectureBoard).toHaveBeenCalledTimes(calls);
    expect(architecture.getArchitectureGraph).toHaveBeenCalledTimes(1);
  });

  it('keeps the place when a new graph arrives, and falls back to the board above an item that is gone', async () => {
    await open(HOME + '?at=d%3Aweb%2Fui&list=flows');
    watch.all({ graph: info('g1'), freshness: fresh });
    await boardShown('d:web/ui');
    // The refresh kept the folder: the same place is read from the new graph.
    watch.saved({ graph: info('g2'), freshness: fresh, history: [info('g1')] });
    await boardShown('d:web/ui', 'g2');
    expect(place().get('at')).toBe('d:web/ui');
    expect(place().get('list')).toBe('flows');
    expect(architecture.getArchitectureGraph).toHaveBeenCalledTimes(2);
    // The next refresh removed the folder: the board above it takes its place, and the page says so.
    gone.add('d:web/ui');
    watch.saved({ graph: info('g3'), freshness: fresh, history: [info('g2'), info('g1')] });
    await boardShown('a:web', 'g3');
    expect(place().get('at')).toBe('a:web');
    expect(place().get('list')).toBe('flows');
    expect(text()).toContain('Screens is no longer in this graph. The page shows Website instead.');
  });

  it('opens a new answer on its own board, draws it on the smallest board that holds its items, and returns to where the person was', async () => {
    await open(HOME + '?at=a%3Aserver');
    watch.all({ graph: info('g1'), freshness: fresh, chatId: 'chat-1' });
    await boardShown('a:server');
    expect(root.querySelector('section[aria-label="Answer of the agent"]')).toBeNull();
    watch.saved({ graph: info('g1'), freshness: fresh, chatId: 'chat-1', answers: [{
      id: 'answer-1', chatId: 'chat-1', graphId: 'g1', text: 'The approval starts on the page and ends in the orders table.',
      items: [{ itemId: 'f:web/page.ts', note: 'starts here' }, { itemId: 't:orders' }], unknownItems: ['f:missing.ts'],
    }] });
    await shown('The approval starts on the page and ends in the orders table.');
    // A new answer opens at once on one board of its items, as Floorplan opens the board of an answer.
    expect(place().get('one')).toBe('1');
    await vi.waitFor(() => expect(architecture.getArchitectureBoard.mock.calls.at(-1)![0]).toMatchObject({ itemIds: ['f:web/page.ts', 't:orders'] }));
    // Show on the map draws the answer on the smallest board that holds its items.
    button('Show on the map').click();
    await vi.waitFor(() => expect(place().get('one')).toBeNull());
    await vi.waitFor(() => expect(place().get('at')).toBeNull());
    await boardShown('sys');
    expect(place().get('answer')).toBe('answer-1');
    await vi.waitFor(() => {
      expect(view().marks?.get('a:web')).toEqual({ tone: 'answer', order: 1, note: 'starts here' });
      expect(view().marks?.get('t:orders')).toEqual({ tone: 'answer', order: 2 });
    });
    expect(view().marks?.size).toBe(2);
    expect(view().dimUnmarked).toBe(true);
    // The strip is short: the first words, the items in one row, and no list that grows with the answer.
    const strip = root.querySelector('section[aria-label="Answer of the agent"]')!;
    expect([...strip.querySelectorAll('ol[aria-label="Items of the answer"] button')].map((el) => el.textContent)).toEqual(['1page.ts', '2Orders table']);
    expect(strip.textContent).not.toContain('starts here');
    expect(root.querySelector('aside[aria-label="The whole answer"]')).toBeNull();
    // The whole answer opens beside the board, with every item, its note and what the agent named in vain.
    button('Show the whole answer').click();
    await vi.waitFor(() => expect(place().get('list')).toBe('answer'));
    await vi.waitFor(() => expect(root.querySelector('aside[aria-label="The whole answer"]')).not.toBeNull());
    const whole = root.querySelector('aside[aria-label="The whole answer"]')!;
    expect(whole.parentElement?.className).toBe('arch-body');
    expect(whole.textContent).toContain('The approval starts on the page and ends in the orders table.');
    expect(whole.textContent).toContain('starts here');
    expect(whole.textContent).toContain('The agent named 1 item that this graph does not hold: f:missing.ts.');
    button('Back to where I was').click();
    await boardShown('a:server');
    expect(place().get('answer')).toBeNull();
    expect(place().get('at')).toBe('a:server');
    expect(root.querySelector('section[aria-label="Answer of the agent"]')).toBeNull();
    // The whole answer closes with its answer.
    expect(place().get('list')).toBeNull();
    expect(root.querySelector('aside[aria-label="The whole answer"]')).toBeNull();
    expect(view().marks?.size).toBe(0);
  });

  it('plays a flow step by step, says how each step is reached, and opens the evidence at its line', async () => {
    await open(HOME + '?flow=approve');
    watch.all({ graph: info('g1'), freshness: fresh });
    await shown('Step 1 of 3');
    await boardShown('a:web');
    expect(text()).toContain('The screen sends the approval.');
    expect(text()).toContain('written by the agent');
    await vi.waitFor(() => expect(view().marks?.get('f:web/page.ts')).toEqual({ tone: 'current', order: 1, note: 'The screen sends the approval.' }));
    button('Next step').click();
    await shown('Step 2 of 3');
    expect(place().get('step')).toBe('2');
    await boardShown('a:server');
    expect(text()).toContain('This step crosses a process boundary, from website to server.');
    expect(text()).toContain('Reached by a remote call. The scan observed this connection in the source.');
    await vi.waitFor(() => expect(view().marks?.get('f:server/api.go')).toEqual({ tone: 'current', order: 2 }));
    // The third step is one board up, so the link to it is marked on the system view.
    button('Next step').click();
    await shown('Step 3 of 3');
    await boardShown('sys');
    expect(text()).toContain('This connection is inferred, and the scan did not find it in the source.');
    await vi.waitFor(() => expect(view().marks?.get('t:orders')?.tone).toBe('current'));
    expect(view().marks?.get('a:server')).toEqual({ tone: 'step', order: 2 });
    expect(view().markedLinks?.has(linkKey('a:server', 't:orders'))).toBe(true);
    button('Previous step').click();
    await shown('Step 2 of 3');
    button('src/server/api.go:42').click();
    // The link names the file, the line and the place to return to, which is the flow at its step.
    await vi.waitFor(() => expect(location.hash).toContain('#/r/repo/files?checkout=f%3Amain&f=src%2Fserver%2Fapi.go&line=42&back='));
    const back = architectureReturn(new URLSearchParams(location.hash.split('?')[1]));
    expect(back.split('?')[0]).toBe('/r/repo/design/architecture');
    expect(Object.fromEntries(new URLSearchParams(back.split('?')[1]))).toMatchObject({ flow: 'approve', step: '2', at: 'a:server' });
  });

  it('shows a flow on a phone as one line, opens the rest on demand, and closes the list when the flow starts', async () => {
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(max-width: 860px)', addEventListener() {}, removeEventListener() {} }));
    await open(HOME + '?list=flows');
    watch.all({ graph: info('g1'), freshness: fresh });
    await boardShown('sys');
    await shown('Approve an order');
    [...root.querySelectorAll<HTMLButtonElement>('.arch-list .arch-row-main')].find((el) => el.textContent?.includes('Approve an order'))!.click();
    await shown('Step 1 of 3');
    // The list gave its room to the board, so that the person sees the steps being marked.
    expect(place().get('list')).toBeNull();
    expect(root.querySelector('.arch-list')).toBeNull();
    const strip = root.querySelector('section[aria-label="Flow: Approve an order"]')!;
    expect(strip.className).toContain('compact');
    expect(strip.querySelector('h3')!.textContent).toBe('page.ts');
    expect(strip.textContent).not.toContain('The screen sends the approval.');
    expect(strip.querySelector('ol')).toBeNull();
    const more = button('Details of the step');
    expect(more.getAttribute('aria-expanded')).toBe('false');
    more.click();
    await shown('The screen sends the approval.');
    expect(button('Details of the step').getAttribute('aria-expanded')).toBe('true');
    expect(strip.querySelectorAll('ol[aria-label="Steps of the flow"] button')).toHaveLength(3);
    // The details stay open from step to step, and they name the crossing and the evidence.
    button('Next step').click();
    await shown('Step 2 of 3');
    expect(strip.querySelector('h3')!.textContent).toBe('api.go');
    expect(strip.querySelector('.arch-cross-mark')?.getAttribute('aria-label')).toBe('This step crosses a process boundary, from website to server.');
    expect(strip.textContent).toContain('src/server/api.go:42');
  });

  it('falls back to the nearest folder that still exists after a reload onto an item that the graph lost', async () => {
    // Nothing was shown before, so the page knows the lost file only by the path in its identifier.
    await open(HOME + '?at=f%3Aweb%2Fui%2Fold-form.ts');
    watch.all({ graph: info('g1'), freshness: fresh });
    await boardShown('d:web/ui');
    expect(place().get('at')).toBe('d:web/ui');
    expect(text()).toContain('web/ui/old-form.ts is no longer in this graph. The page shows Screens instead.');
    expect(architecture.searchArchitecture).not.toHaveBeenCalled();
  });

  it('finds the board of the files beside a lost item by a search when no folder above it is a card', async () => {
    architecture.searchArchitecture.mockImplementation(async (request: { query: string }) => create(SearchArchitectureResponseSchema, request.query === 'server'
      ? { hits: [{ card: { id: 'f:server/api.go', label: 'api.go', path: 'server/api.go' }, boardId: 'a:server' }], total: 1 } : {}));
    await open(HOME + '?at=s%3Aserver%2Fhandlers%2Fold.go%23Handle');
    watch.all({ graph: info('g1'), freshness: fresh });
    await boardShown('a:server');
    expect(place().get('at')).toBe('a:server');
    expect(text()).toContain('server/handlers/old.go is no longer in this graph. The page shows Server instead.');
    // The file and both folders were tried first, nearest first, and then the folders were searched for.
    const asked = architecture.getArchitectureBoard.mock.calls.map(([request]) => (request as { itemId: string }).itemId);
    expect(asked.slice(0, 4)).toEqual(['s:server/handlers/old.go#Handle', 'f:server/handlers/old.go', 'd:server/handlers', 'd:server']);
    expect(architecture.searchArchitecture.mock.calls.map(([request]) => (request as { query: string }).query)).toEqual(['server/handlers', 'server']);
  });

  it('shows the system view with a notice when nothing near a lost item is left', async () => {
    architecture.searchArchitecture.mockResolvedValue(create(SearchArchitectureResponseSchema, {}));
    await open(HOME + '?at=f%3Atools%2Fold%2Fgone.py');
    watch.all({ graph: info('g1'), freshness: fresh });
    await boardShown('sys');
    expect(place().get('at')).toBeNull();
    expect(text()).toContain('tools/old/gone.py is no longer in this graph. The page shows the system view instead.');
  });

  it('says when the checkout moved on, refreshes only when asked, and stays readable while the runner is offline', async () => {
    await open();
    watch.all({ graph: info('g1'), freshness: { checked: true, runnerOnline: true, stale: true, revision: 'fedcba9876543210', compared: true, changedFiles: 3, paths: ['src/a.ts'] } });
    await boardShown('sys');
    // The path at the top of the map says the graph is out of date, and opens what it was drawn from.
    expect(text()).toContain('Out of date');
    expect(text()).not.toContain('Drawn from commit');
    root.querySelector<HTMLButtonElement>('.arch-head-more > button[aria-expanded]')!.click();
    await shown('Drawn from commit 01234567 on main.');
    expect(text()).toContain('The checkout is now at fedcba98, and 3 files have changed.');
    expect(root.querySelector('.arch-fresh')!.classList.contains('stale')).toBe(true);
    expect(architecture.estimateArchitectureAnalysis).not.toHaveBeenCalled();
    architecture.startArchitectureAnalysis.mockResolvedValue(create(StartArchitectureAnalysisResponseSchema, {
      job: { id: 'job-8', state: ArchitectureJobState.RUNNING, stage: ArchitectureJobStage.SCANNING, refresh: true },
    }));
    button('Refresh').click();
    await shown('A refresh reads only the files that changed, on Laptop.');
    await vi.waitFor(() => expect(architecture.estimateArchitectureAnalysis).toHaveBeenCalledTimes(1));
    button('Start the refresh').click();
    await vi.waitFor(() => expect(architecture.startArchitectureAnalysis).toHaveBeenCalledTimes(1));
    expect(architecture.startArchitectureAnalysis.mock.calls[0]![0]).toMatchObject({ repositoryId: 'repo', refresh: true, useAgent: false, harness: '', signInId: '' });
    // The job runs beside the graph: one strip, Refresh disabled, and the board still shown.
    await shown('Refreshing.');
    expect(button('Refresh').disabled).toBe(true);
    expect(view().board?.focus?.id).toBe('sys');
    button('Refresh').click();
    expect(architecture.startArchitectureAnalysis).toHaveBeenCalledTimes(1);

    watch.saved({ graph: info('g1'), freshness: { checked: false, runnerOnline: false } });
    await shown('Laptop is offline, so the page cannot compare the checkout. The graph stays readable.');
    expect(root.querySelector('.arch-fresh')!.classList.contains('offline')).toBe(true);
    expect(view().board?.focus?.id).toBe('sys');
    button('Refresh').click();
    await shown('Laptop is offline. Connect that runner to refresh.');
    expect(button('Start the refresh').disabled).toBe(true);
    expect(architecture.estimateArchitectureAnalysis).toHaveBeenCalledTimes(1);
  });

  it('keeps a failed job beside the saved graph, with Retry', async () => {
    await open();
    watch.all({ graph: info('g1'), freshness: fresh, job: {
      id: 'job-5', state: ArchitectureJobState.FAILED, failure: ArchitectureFailureKind.RUNNER_OFFLINE, runnerName: 'Laptop', checkout: folder('main'), refresh: true,
    } });
    await boardShown('sys');
    expect(text()).toContain('Laptop went offline while it read the checkout. The saved graph below is unchanged.');
    button('Retry').click();
    await vi.waitFor(() => expect(architecture.startArchitectureAnalysis).toHaveBeenCalledTimes(1));
    expect(architecture.startArchitectureAnalysis.mock.calls[0]![0]).toMatchObject({ refresh: true, useAgent: false, checkout: expect.objectContaining(folder('main')) });
  });

  it('reads the board and the open item again when a batch of descriptions was saved', async () => {
    await open(HOME + '?at=a%3Aweb&item=f%3Aweb%2Fpage.ts');
    const job = { id: 'job-8', state: ArchitectureJobState.RUNNING, stage: ArchitectureJobStage.DESCRIBING, useAgent: true, graphId: 'g1' };
    watch.all({ graph: info('g1'), freshness: fresh, job, correctionsVersion: 1n });
    await vi.waitFor(() => expect((seen.item as ItemPanelProps)?.item?.card?.id).toBe('f:web/page.ts'));
    const boards = architecture.getArchitectureBoard.mock.calls.length, items = architecture.getArchitectureItem.mock.calls.length;
    watch.saved({ graph: info('g1'), freshness: fresh, job, correctionsVersion: 2n });
    await vi.waitFor(() => expect(architecture.getArchitectureBoard.mock.calls.length).toBeGreaterThan(boards));
    await vi.waitFor(() => expect(architecture.getArchitectureItem.mock.calls.length).toBeGreaterThan(items));
    // The person cancels. The graph and its descriptions stay, and the page does not say that nothing was saved.
    watch.saved({ graph: info('g1'), freshness: fresh, job: { ...job, state: ArchitectureJobState.CANCELLED }, correctionsVersion: 3n });
    await shown('The analysis was cancelled');
    expect(text()).not.toContain('Nothing was saved');
    expect(text()).not.toContain('is unchanged');
  });

  it('opens the item of the address, and sends a question about it to the dedicated conversation', async () => {
    architecture.askArchitecture.mockResolvedValue({ chatId: 'chat-1', agentId: 'agent-1' });
    await open(HOME + '?at=a%3Aweb&item=f%3Aweb%2Fpage.ts');
    watch.all({ graph: info('g1'), freshness: fresh, chatId: 'chat-1' });
    await boardShown('a:web');
    await vi.waitFor(() => expect((seen.item as ItemPanelProps)?.item?.card?.id).toBe('f:web/page.ts'));
    expect(view().selected).toBe('f:web/page.ts');
    // The chat button of the rail opens the conversation, whose question is about the selected item.
    root.querySelector<HTMLButtonElement>('[data-arch-ask]')!.click();
    await shown('page.ts');
    const field = root.querySelector<HTMLInputElement>('#arch-ask-field')!;
    field.value = 'What happens after I approve?';
    field.dispatchEvent(new Event('input', { bubbles: true }));
    await vi.waitFor(() => expect(button('Ask').disabled).toBe(false));
    button('Ask').click();
    await vi.waitFor(() => expect(architecture.askArchitecture).toHaveBeenCalledTimes(1));
    const [question, options] = architecture.askArchitecture.mock.calls[0]! as [Record<string, unknown>, { headers: Record<string, string> }];
    expect(question).toMatchObject({ repositoryId: 'repo', text: 'What happens after I approve?', itemIds: ['f:web/page.ts'], graphId: 'g1' });
    expect(options.headers['Lgtm-Request-Key']).toBeTruthy();
    await vi.waitFor(() => expect(place().get('ask')).toBe('1'));
    // The evidence of an item opens the Files page of the same repository at the checkout of the graph.
    (seen.item as ItemPanelProps).onOpenSource('src/web/page.ts', 7);
    await vi.waitFor(() => expect(location.hash).toContain('#/r/repo/files?checkout=f%3Amain&f=src%2Fweb%2Fpage.ts&line=7&back='));
    expect(architectureReturn(new URLSearchParams(location.hash.split('?')[1]))).toBe('/r/repo/design/architecture?' + new URLSearchParams({ at: 'a:web', item: 'f:web/page.ts', ask: '1' }));
  });

  it('saves a correction from the item panel, reads the graph again, and removes a correction from its list', async () => {
    architecture.saveArchitectureCorrection.mockResolvedValue({ correction: { id: 'c2' } });
    architecture.removeArchitectureCorrection.mockResolvedValue({});
    architecture.getArchitectureGraph.mockImplementation(async (request: { graphId: string }) => create(GetArchitectureGraphResponseSchema, {
      graph: { info: info(request.graphId), corrections: [{ id: 'c1', kind: ArchitectureCorrectionKind.RENAME, itemId: 'a:web', text: 'Shop front', applied: true }] },
    }));
    await open(HOME + '?at=a%3Aweb&item=f%3Aweb%2Fpage.ts&list=corrections');
    watch.all({ graph: info('g1'), freshness: fresh });
    await boardShown('a:web');
    await shown('web is named “Shop front”.');
    await vi.waitFor(() => expect((seen.item as ItemPanelProps)?.item?.card?.id).toBe('f:web/page.ts'));
    const boards = architecture.getArchitectureBoard.mock.calls.length;
    (seen.item as ItemPanelProps).onCorrect({ kind: ArchitectureCorrectionKind.RENAME, itemId: 'f:web/page.ts', text: 'Order page' });
    await vi.waitFor(() => expect(architecture.saveArchitectureCorrection).toHaveBeenCalledTimes(1));
    const [saved, options] = architecture.saveArchitectureCorrection.mock.calls[0]! as [Record<string, unknown>, { headers: Record<string, string> }];
    expect(saved).toEqual({ repositoryId: 'repo', correction: { kind: ArchitectureCorrectionKind.RENAME, itemId: 'f:web/page.ts', text: 'Order page' } });
    expect(options.headers['Lgtm-Request-Key']).toBeTruthy();
    // The graph keeps its identifier, so the page reads its board and its lists again.
    await vi.waitFor(() => expect(architecture.getArchitectureBoard.mock.calls.length).toBe(boards + 1));
    await vi.waitFor(() => expect(architecture.getArchitectureGraph).toHaveBeenCalledTimes(2));
    await vi.waitFor(() => expect(button('Remove').disabled).toBe(false));
    button('Remove').click();
    await vi.waitFor(() => expect(architecture.removeArchitectureCorrection).toHaveBeenCalledTimes(1));
    expect(architecture.removeArchitectureCorrection.mock.calls[0]![0]).toEqual({ repositoryId: 'repo', correctionId: 'c1' });
    await vi.waitFor(() => expect(architecture.getArchitectureGraph).toHaveBeenCalledTimes(3));
  });

  it('plays a flow from its list, traces a path between two items, and says when no path exists', async () => {
    architecture.traceArchitecturePath.mockResolvedValue({});
    await open(HOME + '?list=flows');
    watch.all({ graph: info('g1'), freshness: fresh });
    await boardShown('sys');
    await shown('Approve an order');
    [...root.querySelectorAll<HTMLButtonElement>('.arch-list .arch-row-main')].find((el) => el.textContent?.includes('Approve an order'))!.click();
    await shown('Step 1 of 3');
    expect(place().get('flow')).toBe('approve');
    expect(place().get('was')).toBeTruthy();
    button('Close and stay here').click();
    await vi.waitFor(() => expect(place().get('flow')).toBeNull());
    // The item panel asks for a path. The server finds none, and the page says so in a sentence.
    view().onSelect('a:web');
    await vi.waitFor(() => expect((seen.item as ItemPanelProps)?.item?.card?.id).toBe('a:web'));
    (seen.item as ItemPanelProps).onTrace('a:web', 't:orders');
    await shown('No path of connections joins Website and Orders table in this graph.');
    expect(architecture.traceArchitecturePath.mock.calls[0]![0]).toEqual({ graphId: 'g1', from: 'a:web', to: 't:orders' });
    architecture.traceArchitecturePath.mockResolvedValue({ flow: create(ArchitectureFlowSchema, { id: 'trace', title: 'Website to Server', origin: 'traced', steps: [{ itemId: 'a:web', label: 'Website' }, { itemId: 'a:server', label: 'Server', basis: ArchitectureBasis.OBSERVED, linkKind: ArchitectureLinkKind.HTTP }] }) });
    (seen.item as ItemPanelProps).onTrace('a:web', 'a:server');
    await shown('Step 1 of 2');
    expect(text()).toContain('traced from the source');
    await vi.waitFor(() => expect(view().markedLinks?.has(linkKey('a:web', 'a:server'))).toBe(true));
  });

  it('asks for an account before the first question', async () => {
    architecture.askArchitecture.mockResolvedValue({ chatId: 'chat-9', agentId: 'agent-9' });
    await open();
    watch.all({ graph: info('g1'), freshness: fresh });
    await boardShown('sys');
    // The chat button of the rail opens the conversation, which asks for the account with the first question.
    root.querySelector<HTMLButtonElement>('[data-arch-ask]')!.click();
    await shown('A question uses tokens of the account that you choose.');
    const first = root.querySelector<HTMLFormElement>('form.arch-first')!;
    const field = first.querySelector<HTMLTextAreaElement>('#arch-ask-field')!;
    field.value = 'How does sign-in work?';
    field.dispatchEvent(new Event('input', { bubbles: true }));
    expect(architecture.askArchitecture).not.toHaveBeenCalled();
    await vi.waitFor(() => expect(first.querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled).toBe(false));
    first.querySelector<HTMLButtonElement>('button[type="submit"]')!.click();
    await vi.waitFor(() => expect(architecture.askArchitecture).toHaveBeenCalledTimes(1));
    expect(architecture.askArchitecture.mock.calls[0]![0]).toMatchObject({ repositoryId: 'repo', text: 'How does sign-in work?', graphId: 'g1', ...account });
    // The server may detach a conversation after a cancelled analysis.
    watch.saved({ graph: info('g1'), freshness: fresh, chatId: 'chat-9', agentId: 'agent-9' });
    await vi.waitFor(() => expect(root.querySelector('form.arch-first')).toBeNull());
    watch.saved({ graph: info('g1'), freshness: fresh });
    await vi.waitFor(() => expect(root.querySelector('form.arch-first')).not.toBeNull());
  });
});
