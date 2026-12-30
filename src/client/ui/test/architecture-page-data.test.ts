// The data layer and the decisions of the Architecture page, against a client object that the test controls.
import { describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import {
  ArchitectureAnalysis, ArchitectureAnswerSchema, ArchitectureBasis, ArchitectureBoardSchema, ArchitectureExportFormat, ArchitectureFailureKind, ArchitectureFlowSchema,
  ArchitectureFreshnessSchema, ArchitectureGraphInfoSchema, ArchitectureGraphSchema, ArchitectureJobSchema, ArchitectureJobStage, ArchitectureJobState,
  ArchitectureLinkKind, ArchitectureStateSchema, ExportArchitectureResponseSchema, GetArchitectureBoardResponseSchema, GetArchitectureGraphResponseSchema,
  SaveArchitectureCorrectionResponseSchema, StartArchitectureAnalysisResponseSchema, WatchArchitectureResponseSchema, type WatchArchitectureResponse,
} from '@lgtm/api/architecture';
import {
  architectureReturn, choiceOfJob, exportArchitecture, graphReader, keepReturn, saveCorrection, sourcePath, startAnalysis, startRequest, watchArchitecture,
} from '../src/server/architecture';
import type { SessionScope } from '../src/server/sync';
import { linkKey } from '../src/screens/architecture/board/types';
import {
  analysisOf, answerPointers, boardOf, cardFor, incompleteView, chainOf, costText, crossingText, failureText, fallbacks, firstWords, flowPointers, freshnessView, marksFor, pathAncestors, pathIn,
  phaseOf, plain, recentBoardIds, sharedBoard, stepReach, workGroups,
} from '../src/screens/architecture/logic';
import { goBack, guided, HOME, lead, moveTo, placeAddress, readPlace, settle, WHOLE_ANSWER, writePlace } from '../src/screens/architecture/place';

const folder = (id: string) => ({ place: { case: 'folderId' as const, value: id } });
const tick = () => new Promise((done) => setTimeout(done, 0));

function scopeWith(architecture: Record<string, unknown>): SessionScope {
  return { clients: { architecture }, url: 'https://studio.example', signal: new AbortController().signal, isCurrent: () => true } as unknown as SessionScope;
}

async function* frames(list: WatchArchitectureResponse[], hold?: AbortSignal): AsyncGenerator<WatchArchitectureResponse> {
  for (const frame of list) yield frame;
  if (hold) await new Promise<void>((done) => hold.addEventListener('abort', () => done(), { once: true }));
}

describe('the watch of the Architecture state', () => {
  it('gives the state of the repository and each later change, and ignores a change before the first list', async () => {
    const seen: string[] = [];
    const saved = (id: string) => create(WatchArchitectureResponseSchema, { change: { case: 'saved', value: { repositoryId: 'repo', chatId: id } } });
    const watch = vi.fn((_request: unknown, options: { signal: AbortSignal }) => frames([
      saved('too-early'),
      create(WatchArchitectureResponseSchema, { change: { case: 'all', value: { states: [{ repositoryId: 'repo', chatId: 'first' }] } } }),
      saved('second'),
    ], options.signal));
    const stop = watchArchitecture(scopeWith({ watchArchitecture: watch }), 'repo', (state) => seen.push(state.chatId), () => {});
    await tick();
    expect(watch).toHaveBeenCalledTimes(1);
    expect(watch.mock.calls[0]![0]).toEqual({ repositoryId: 'repo' });
    expect(seen).toEqual(['first', 'second']);
    stop();
  });

  it('gives an empty state for a repository that the server lists nothing for', async () => {
    const states: { repositoryId: string; graph: unknown }[] = [];
    const watch = (_request: unknown, options: { signal: AbortSignal }) => frames([
      create(WatchArchitectureResponseSchema, { change: { case: 'all', value: { states: [] } } }),
    ], options.signal);
    const stop = watchArchitecture(scopeWith({ watchArchitecture: watch }), 'repo', (state) => states.push(state), () => {});
    await tick();
    expect(states).toHaveLength(1);
    expect(states[0]!.repositoryId).toBe('repo');
    expect(states[0]!.graph).toBeUndefined();
    stop();
  });

  it('says why the watch failed', async () => {
    const errors: string[] = [];
    // eslint-disable-next-line require-yield
    const watch = async function* () { throw new ConnectError('The repository is unknown.', Code.NotFound); };
    const stop = watchArchitecture(scopeWith({ watchArchitecture: watch }), 'repo', () => {}, (text) => errors.push(text));
    await tick();
    expect(errors).toEqual(['The repository is unknown.']);
    stop();
  });
});

describe('starting an analysis', () => {
  const agentChoice = { checkout: folder('main'), useAgent: true, refresh: false, harness: 'claude', signInId: 'account-1', modelId: 'model-a', effortId: 'high' };

  it('sends the chosen values under a request key', async () => {
    const start = vi.fn(async () => create(StartArchitectureAnalysisResponseSchema, { job: { id: 'job-1', state: ArchitectureJobState.RUNNING } }));
    const reply = await startAnalysis(scopeWith({ startArchitectureAnalysis: start }), 'repo', agentChoice);
    expect(reply.job?.id).toBe('job-1');
    const [request, options] = start.mock.calls[0]! as unknown as [Record<string, unknown>, { headers: Record<string, string> }];
    expect(request).toEqual({ repositoryId: 'repo', checkout: folder('main'), useAgent: true, refresh: false, harness: 'claude', signInId: 'account-1', modelId: 'model-a', effortId: 'high', retry: false });
    expect(options.headers['Lgtm-Request-Key']).toMatch(/^[0-9a-f]{32}$/);
  });

  it('names no account for a scan alone', () => {
    expect(startRequest('repo', { ...agentChoice, useAgent: false })).toEqual({
      repositoryId: 'repo', checkout: folder('main'), useAgent: false, refresh: false, harness: '', signInId: '', modelId: '', effortId: '', retry: false,
    });
    // A retry runs only an agent again.
    expect(startRequest('repo', { ...agentChoice, useAgent: false, retry: true }).retry).toBe(false);
    expect(startRequest('repo', { ...agentChoice, retry: true }).retry).toBe(true);
  });

  it('keeps the key of a call that got no answer, and takes a new key after an answer', async () => {
    const keys: string[] = [];
    let attempt = 0;
    const start = vi.fn(async (_request: unknown, options: { headers: Record<string, string> }) => {
      keys.push(options.headers['Lgtm-Request-Key']!);
      if (attempt++ === 0) throw new ConnectError('no answer', Code.DeadlineExceeded);
      return create(StartArchitectureAnalysisResponseSchema, {});
    });
    const scope = scopeWith({ startArchitectureAnalysis: start });
    await expect(startAnalysis(scope, 'repo', agentChoice)).rejects.toThrow();
    await startAnalysis(scope, 'repo', agentChoice);
    await startAnalysis(scope, 'repo', agentChoice);
    expect(keys[1]).toBe(keys[0]);
    expect(keys[2]).not.toBe(keys[0]);
  });

  it('retries with the choices of the job that ended', () => {
    const job = create(ArchitectureJobSchema, { checkout: folder('main'), useAgent: true, refresh: true, harness: 'codex', signInId: 'a', modelId: 'm', effortId: 'e' });
    expect(choiceOfJob(job)).toEqual({ checkout: job.checkout, useAgent: true, refresh: true, harness: 'codex', signInId: 'a', modelId: 'm', effortId: 'e', retry: false });
    // A job that kept its scan or its partial graph retries on it.
    expect(choiceOfJob({ ...job, retryAvailable: true }).retry).toBe(true);
  });
});

describe('reading a graph in parts', () => {
  const board = (focus: string) => create(GetArchitectureBoardResponseSchema, { board: { graphId: 'g1', focus: { id: focus || 'sys' } } });

  it('asks for the lists of a graph once, and for each board once', async () => {
    const getGraph = vi.fn(async () => create(GetArchitectureGraphResponseSchema, { graph: { info: { id: 'g1' } } }));
    const getBoard = vi.fn(async (request: { itemId: string }) => board(request.itemId));
    const scope = scopeWith({ getArchitectureGraph: getGraph, getArchitectureBoard: getBoard });
    const reader = graphReader(scope, 'g1');
    expect(graphReader(scope, 'g1')).toBe(reader);
    await Promise.all([reader.graph('repo'), reader.graph('repo')]);
    expect((await reader.graph('repo')).info?.id).toBe('g1');
    expect(getGraph).toHaveBeenCalledTimes(1);
    const query = { itemId: 'a:web', page: 0, hiddenKinds: [], hiddenStatuses: [] };
    expect(reader.boardNow(query)).toBeUndefined();
    await reader.board(query);
    await reader.board({ ...query });
    expect(getBoard).toHaveBeenCalledTimes(1);
    expect(getBoard.mock.calls[0]![0]).toEqual({ graphId: 'g1', ...query });
    expect(reader.boardNow(query)?.focus?.id).toBe('a:web');
    await reader.board({ ...query, page: 1 });
    await reader.board({ ...query, hiddenKinds: [ArchitectureLinkKind.IMPORT] });
    expect(getBoard).toHaveBeenCalledTimes(3);
  });

  it('asks again after a call that failed, and after a correction', async () => {
    let fail = true;
    const getBoard = vi.fn(async (request: { itemId: string }) => {
      if (fail) { fail = false; throw new ConnectError('gone', Code.Unavailable); }
      return board(request.itemId);
    });
    const save = vi.fn(async () => create(SaveArchitectureCorrectionResponseSchema, { correction: { id: 'c1' } }));
    const scope = scopeWith({ getArchitectureBoard: getBoard, saveArchitectureCorrection: save });
    const query = { itemId: '', page: 0, hiddenKinds: [], hiddenStatuses: [] };
    await expect(graphReader(scope, 'g1').board(query)).rejects.toThrow();
    await graphReader(scope, 'g1').board(query);
    expect(getBoard).toHaveBeenCalledTimes(2);
    const before = graphReader(scope, 'g1');
    const saved = await saveCorrection(scope, 'repo', { kind: 1, itemId: 'a:web', text: 'Website' });
    expect(saved?.id).toBe('c1');
    expect((save.mock.calls[0]! as unknown as [unknown, { headers: Record<string, string> }])[1].headers['Lgtm-Request-Key']).toBeTruthy();
    expect(graphReader(scope, 'g1')).not.toBe(before);
    await graphReader(scope, 'g1').board(query);
    expect(getBoard).toHaveBeenCalledTimes(3);
    // A batch of descriptions raises the watched version, and a caller with an older one shares the newer reader.
    const described = graphReader(scope, 'g1', 2n);
    await described.board(query);
    expect(getBoard).toHaveBeenCalledTimes(4);
    expect(graphReader(scope, 'g1', 2n)).toBe(described);
    expect(graphReader(scope, 'g1', 1n)).toBe(described);
  });

  it('joins the parts of an export under the name that the server gave', async () => {
    const text = new TextEncoder();
    const stream = async function* () {
      yield create(ExportArchitectureResponseSchema, { data: text.encode('{"a":'), fileName: 'studio-architecture.json', mediaType: 'application/json' });
      yield create(ExportArchitectureResponseSchema, { data: text.encode('1}') });
    };
    const exported = vi.fn(stream);
    const file = await exportArchitecture(scopeWith({ exportArchitecture: exported }), 'g1', ArchitectureExportFormat.JSON);
    expect((exported.mock.calls[0] as unknown[])[0]).toEqual({ graphId: 'g1', format: ArchitectureExportFormat.JSON });
    expect(file.fileName).toBe('studio-architecture.json');
    expect(file.mediaType).toBe('application/json');
    expect(new TextDecoder().decode(new Uint8Array(file.parts.flatMap((part) => [...part])))).toBe('{"a":1}');
  });
});

describe('the address of a source location', () => {
  it('opens the Files page of the repository at the checkout of the graph, with the file and the line', () => {
    expect(sourcePath('repo', create(ArchitectureGraphInfoSchema, { checkout: folder('main') }).checkout, 'src/app/main.ts', 42))
      .toBe('/r/repo/files?checkout=f%3Amain&f=src%2Fapp%2Fmain.ts&line=42');
  });
  it('leaves the line out for a whole file', () => {
    expect(sourcePath('repo', folder('main') as never, 'README.md')).toBe('/r/repo/files?checkout=f%3Amain&f=README.md');
  });
  it('carries the Architecture place to return to, and the Files page reads it back', () => {
    const place = '/r/repo/design/architecture?flow=approve&step=3&at=e%3APOST+%2Fapi';
    const address = sourcePath('repo', folder('main') as never, 'src/app/main.ts', 42, place);
    expect(address.startsWith('/r/repo/files?checkout=f%3Amain&f=src%2Fapp%2Fmain.ts&line=42&back=')).toBe(true);
    const query = new URLSearchParams(address.split('?')[1]);
    expect(architectureReturn(query)).toBe(place);
    // The address of another file keeps the way back.
    expect(architectureReturn(new URLSearchParams(keepReturn('/r/repo/files?checkout=f%3Amain&f=README.md', query).split('?')[1]))).toBe(place);
    expect(keepReturn('/r/repo/files', query)).toBe('/r/repo/files?' + new URLSearchParams({ back: place }));
    expect(keepReturn('/r/repo/files?f=a', new URLSearchParams('f=b'))).toBe('/r/repo/files?f=a');
  });
  it('accepts only the address of an Architecture page as the way back', () => {
    const back = (value: string) => architectureReturn(new URLSearchParams({ back: value }));
    expect(back('/r/repo/design/architecture')).toBe('/r/repo/design/architecture');
    expect(back('/p/project-1/design/architecture?item=f%3Aa')).toBe('/p/project-1/design/architecture?item=f%3Aa');
    for (const other of ['', '/home', '/r/repo/files', '/r/repo/design/architecture/more', '//evil.example/r/x/design/architecture', 'https://evil.example/r/x/design/architecture',
      'javascript:alert(1)', '/r/repo/design/architecture#x', '/r/a/b/design/architecture']) expect(back(other)).toBe('');
    expect(architectureReturn(new URLSearchParams('f=a'))).toBe('');
  });
});

describe('the recent work', () => {
  it('groups the changes under their tasks in the order of the work, and puts the other changes last', () => {
    const graph = create(ArchitectureGraphSchema, {
      recentWork: [{ taskId: 'new', label: '2.1' }, { taskId: 'old', label: '1.1' }, { taskId: 'none', label: '3.1' }],
      recentChanges: [
        { path: 'a.go', itemId: 'f:a.go', taskId: 'old' }, { path: 'b.go', itemId: 'f:b.go', taskId: '' },
        { path: 'c.go', itemId: 'f:c.go', taskId: 'new' }, { path: 'gone.go', itemId: '', taskId: 'new' }, { path: 'd.go', itemId: 'f:d.go', taskId: 'unknown' },
      ],
    });
    expect(workGroups(graph).map((g) => [g.work?.taskId ?? 'other', g.changes.map((c) => c.path)]))
      .toEqual([['new', ['c.go', 'gone.go']], ['old', ['a.go']], ['other', ['b.go', 'd.go']]]);
    expect(recentBoardIds(graph, 48)).toEqual(['f:c.go', 'f:a.go', 'f:b.go', 'f:d.go']);
    expect(recentBoardIds(graph, 2)).toEqual(['f:c.go', 'f:a.go']);
    expect(recentBoardIds(undefined, 48)).toEqual([]);
  });
});

describe('the place in the address', () => {
  it('keeps the one focused board only while a flow or an answer plays', () => {
    const one = readPlace(new URLSearchParams('flow=screen:f:a.tsx&one=1&step=3'));
    expect([one.one, one.step]).toEqual([true, 2]);
    expect(writePlace(new URLSearchParams(), one).get('one')).toBe('1');
    expect(readPlace(new URLSearchParams('one=1')).one).toBe(false);
    expect(writePlace(new URLSearchParams(), { ...HOME, one: true }).has('one')).toBe(false);
    expect(lead(one, { answer: 'answer-1' }).one).toBe(false);
    expect(lead(one, { flow: 'other', one: true }).one).toBe(true);
    expect(settle(one).one).toBe(false);
    expect(goBack(one).one).toBe(false);
  });

  it('keeps the Recent work board and the switch of the highlights', () => {
    const recent = readPlace(new URLSearchParams('rw=1&hc=0'));
    expect([recent.recent, recent.highlights]).toEqual([true, false]);
    expect(writePlace(new URLSearchParams(), recent).toString()).toBe('rw=1&hc=0');
    expect(writePlace(new URLSearchParams(), HOME).toString()).toBe('');
    expect(readPlace(new URLSearchParams('')).highlights).toBe(true);
    // A flow, an answer or a tour leads the board instead.
    expect(readPlace(new URLSearchParams('rw=1&flow=f1')).recent).toBe(false);
    expect(lead(recent, { flow: 'f1' }).recent).toBe(false);
    expect(settle(recent).recent).toBe(false);
    expect(settle(recent).highlights).toBe(false);
  });

  it('reads and writes every part, and keeps the keys of other features', () => {
    const query = new URLSearchParams('lead=1&at=a%3Aweb&pg=2&item=f%3Asrc%2Fa.ts&list=findings&flow=approve&step=3&ask=1&hk=1.3&hs=2&graph=g0');
    const place = readPlace(query);
    expect(place).toMatchObject({ focus: 'a:web', page: 2, item: 'f:src/a.ts', list: 'findings', flow: 'approve', step: 2, chat: true, hiddenKinds: [1, 3], hiddenStatuses: [2], graph: 'g0', tour: -1 });
    const written = writePlace(query, place);
    expect(written.get('lead')).toBe('1');
    expect(readPlace(written)).toEqual(place);
    expect(placeAddress('/r/repo/design/architecture', new URLSearchParams(), { ...HOME })).toBe('/r/repo/design/architecture');
    expect(readPlace(new URLSearchParams('list=unknown&pg=-4&tour=2')).list).toBe('');
    expect(readPlace(new URLSearchParams('tour=2')).tour).toBe(1);
  });

  it('remembers where the person was before a flow, and returns there with one change', () => {
    const before = { ...HOME, focus: 'a:web', page: 1, item: 'f:x', list: 'flows' as const };
    const playing = lead(before, { flow: 'approve' });
    expect(guided(playing)).toBe(true);
    const moved = { ...moveTo(playing, 'a:server'), step: 2 };
    // A second flow keeps the first place, not the place that the first flow moved to.
    const again = lead(moved, { answer: 'answer-1' });
    expect(again.flow).toBe('');
    expect(again.was).toBe(playing.was);
    const back = goBack(again);
    expect(back).toMatchObject({ focus: 'a:web', page: 1, item: 'f:x', flow: '', answer: '', was: '', list: 'flows' });
    expect(settle(moved)).toMatchObject({ focus: 'a:server', flow: '', was: '' });
    expect(goBack(lead({ ...HOME }, { tour: 0 })).focus).toBe('');
  });

  it('keeps the whole answer as the panel beside the board, and closes it with its answer', () => {
    const shown = readPlace(new URLSearchParams('answer=answer-1&list=answer'));
    expect(shown.list).toBe(WHOLE_ANSWER);
    expect(readPlace(writePlace(new URLSearchParams(), shown)).list).toBe(WHOLE_ANSWER);
    expect(settle(shown).list).toBe('');
    expect(goBack({ ...shown, was: 'at=a%3Aweb' }).list).toBe('');
    expect(lead(shown, { flow: 'approve' }).list).toBe('');
    // A list is no part of an answer, so it stays.
    expect(settle({ ...shown, list: 'flows' }).list).toBe('flows');
  });
});

describe('which view the page shows', () => {
  const state = (init: Parameters<typeof create<typeof ArchitectureStateSchema>>[1]) => create(ArchitectureStateSchema, init);
  it('follows the graph and the job', () => {
    expect(phaseOf(undefined)).toBe('loading');
    expect(phaseOf(state({}))).toBe('start');
    expect(phaseOf(state({ job: { state: ArchitectureJobState.RUNNING } }))).toBe('running');
    expect(phaseOf(state({ job: { state: ArchitectureJobState.FAILED } }))).toBe('ended');
    expect(phaseOf(state({ job: { state: ArchitectureJobState.CANCELLED } }))).toBe('ended');
    // A saved graph stays readable whatever its job does.
    expect(phaseOf(state({ graph: { id: 'g1' }, job: { state: ArchitectureJobState.RUNNING } }))).toBe('graph');
    expect(phaseOf(state({ graph: { id: 'g1' }, job: { state: ArchitectureJobState.FAILED } }))).toBe('graph');
  });

  it('says why a job failed, by its kind, and what it cost', () => {
    const job = (init: Parameters<typeof create<typeof ArchitectureJobSchema>>[1]) => create(ArchitectureJobSchema, init);
    expect(failureText(job({ state: ArchitectureJobState.FAILED, failure: ArchitectureFailureKind.RUNNER_OFFLINE, runnerName: 'Laptop' }))).toBe('Laptop went offline while it read the checkout.');
    expect(failureText(job({ state: ArchitectureJobState.FAILED, failure: ArchitectureFailureKind.AGENT, failureSentence: 'The turn ended without a plan.' })))
      .toBe('The Architecture agent did not finish its answer. The turn ended without a plan.');
    expect(failureText(job({ state: ArchitectureJobState.CANCELLED }))).toBe('You cancelled this analysis. Nothing was saved from it.');
    expect(failureText(job({ state: ArchitectureJobState.CANCELLED, graphId: 'g1' }))).toBe('The analysis was cancelled');
    expect(costText(job({ useAgent: false }))).toBe('No agent, no cost');
    expect(costText(job({ useAgent: true, tokens: 12_400n, priced: false }))).toBe('12K tokens, not priced');
    expect(costText(job({ useAgent: true, tokens: 2_500_000n, priced: true, estimatedUsdMicros: 3_400_000n, stage: ArchitectureJobStage.PLANNING }))).toBe('2.5M tokens, about $3');
  });
});

describe('the freshness of a graph', () => {
  const graph = create(ArchitectureGraphInfoSchema, { revision: '0123456789abcdef', branch: 'main', dirty: true, dirtyFiles: 2, agentReviewed: true, runnerName: 'Laptop' });
  it('names the revision, the dirty tree and the review', () => {
    const view = freshnessView(graph, create(ArchitectureFreshnessSchema, { checked: true, runnerOnline: true }));
    expect(view.tone).toBe('fresh');
    expect(view.lines).toEqual([
      'Drawn from commit 01234567 on main.', 'The checkout had 2 uncommitted files then.', 'The agent reviewed the boundaries.', 'The checkout has not changed since.',
    ]);
  });
  it('says what changed in a stale checkout', () => {
    const view = freshnessView(graph, create(ArchitectureFreshnessSchema, { checked: true, runnerOnline: true, stale: true, revision: 'fedcba9876543210', compared: true, changedFiles: 3, paths: ['a.ts', 'b.ts'] }));
    expect(view.tone).toBe('stale');
    expect(view.lines.at(-1)).toBe('The checkout is now at fedcba98, and 3 files have changed.');
    expect(view.paths).toEqual(['a.ts', 'b.ts']);
  });
  it('names no count of files that the runner could not count', () => {
    const moved = freshnessView(graph, create(ArchitectureFreshnessSchema, { checked: true, runnerOnline: true, stale: true, revision: 'fedcba9876543210' }));
    expect(moved.tone).toBe('stale');
    expect(moved.lines.at(-1)).toBe('The checkout is now at fedcba98.');
    expect(moved.paths).toEqual([]);
    const edited = freshnessView(graph, create(ArchitectureFreshnessSchema, { checked: true, runnerOnline: true, stale: true, revision: '0123456789abcdef' }));
    expect(edited.lines.at(-1)).toBe('The checkout has changed since.');
    const offline = freshnessView(graph, create(ArchitectureFreshnessSchema, { checked: false, runnerOnline: false, stale: true }));
    expect(offline.lines.at(-1)).toBe('At its last answer, the checkout had changed.');
  });
  it('says that an offline runner cannot be compared, and keeps the last answer', () => {
    const view = freshnessView({ ...graph, agentReviewed: false }, create(ArchitectureFreshnessSchema, { checked: false, runnerOnline: false, stale: true, compared: true, changedFiles: 1 }));
    expect(view.tone).toBe('offline');
    expect(view.lines).toContain('The boundaries follow the folders, and no agent reviewed them.');
    expect(view.lines).toContain('Laptop is offline, so the page cannot compare the checkout. The graph stays readable.');
    expect(view.lines.at(-1)).toBe('At its last answer, 1 file had changed.');
  });
});

describe('where an item sits', () => {
  const crumbs = (...ids: string[]) => ids.map((id) => ({ id, label: id, kind: 0 })) as never;
  it('reads the boards above an item from breadcrumbs that end with the item', () => {
    expect(chainOf('f:src/a.ts', crumbs('sys', 'a:web', 'f:src/a.ts'), 'sys')).toEqual(['', 'a:web']);
    expect(chainOf('a:web', crumbs('sys', 'a:web'), 'sys')).toEqual(['']);
    expect(chainOf('', crumbs('sys'), 'sys')).toEqual([]);
    expect(plain('sys', 'sys')).toBe('');
    expect(boardOf(['', 'a:web'])).toBe('a:web');
    expect(boardOf([])).toBe('');
  });
  it('finds the smallest board that holds every item', () => {
    expect(sharedBoard([['', 'a:web', 'd:web/ui'], ['', 'a:web', 'd:web/data']])).toBe('a:web');
    expect(sharedBoard([['', 'a:web'], ['', 'a:server']])).toBe('');
    expect(sharedBoard([['', 'a:web', 'd:web/ui']])).toBe('d:web/ui');
    expect(sharedBoard([])).toBe('');
  });
  it('falls back to the nearest board above an item that is gone, and to the system view last', () => {
    expect(fallbacks(['', 'a:web', 'd:web/ui'])).toEqual(['d:web/ui', 'a:web', '']);
    expect(fallbacks(undefined)).toEqual(['']);
  });
});

describe('what stands above an item that carries a path', () => {
  it('names the file of a definition and every folder above it, nearest first', () => {
    expect(pathAncestors('s:web/src/api/imports.ts#approveImport')).toEqual(['f:web/src/api/imports.ts', 'd:web/src/api', 'd:web/src', 'd:web']);
    expect(pathAncestors('f:web/src/page.ts')).toEqual(['d:web/src', 'd:web']);
    expect(pathAncestors('d:web/src')).toEqual(['d:web']);
    expect(pathAncestors('f:README.md')).toEqual([]);
  });
  it('names nothing for an item without a path', () => {
    for (const id of ['', 'sys', 'a:web.api', 'e:POST /api/imports/{id}/approve', 't:orders', 'x:mail', 's:broken']) expect(pathAncestors(id)).toEqual([]);
  });
  it('reads the path of an identifier', () => {
    expect(pathIn('s:web/src/a.ts#run')).toBe('web/src/a.ts');
    expect(pathIn('f:web/src/a.ts')).toBe('web/src/a.ts');
    expect(pathIn('d:web')).toBe('web');
    expect(pathIn('a:web')).toBe('');
  });
});

describe('the first words of an answer', () => {
  it('are the first paragraph without the marks of the formatting', () => {
    expect(firstWords('**Approving** an import starts in `web`.\nIt ends in the worker.\n\n1. First\n2. Second')).toBe('Approving an import starts in web. It ends in the worker.');
    expect(firstWords('# Title\n- one [link](https://example.org)\n- two')).toBe('Title one link two');
    expect(firstWords('')).toBe('');
    expect(firstWords('x'.repeat(900))).toHaveLength(600);
  });
});

describe('the marks of a board', () => {
  const board = create(ArchitectureBoardSchema, { focus: { id: 'sys' }, cards: [{ id: 'a:web' }, { id: 'a:server' }], uses: [{ id: 't:orders' }] });
  const chains = new Map<string, string[]>([['f:web/page.ts', ['', 'a:web']], ['f:server/api.go', ['', 'a:server']], ['t:orders', ['']]]);

  it('numbers the steps of a flow, marks the current one, and marks a deeper step on the card that holds it', () => {
    const flow = create(ArchitectureFlowSchema, { id: 'approve', steps: [
      { itemId: 'f:web/page.ts', note: 'The screen sends the approval.' },
      { itemId: 'f:server/api.go', basis: ArchitectureBasis.OBSERVED, linkKind: ArchitectureLinkKind.RPC, crossesProcess: true, process: 'server' },
      { itemId: 't:orders', basis: ArchitectureBasis.INFERRED, linkKind: ArchitectureLinkKind.STORE_WRITE },
      { itemId: 'f:unknown.ts' },
    ] });
    const { marks, links } = marksFor(flowPointers(flow), 1, chains, board, 'step', true);
    expect(marks.get('a:web')).toEqual({ tone: 'step', order: 1, note: 'The screen sends the approval.' });
    expect(marks.get('a:server')).toEqual({ tone: 'current', order: 2 });
    expect(marks.get('t:orders')).toEqual({ tone: 'step', order: 3 });
    expect(marks.size).toBe(3);
    expect(links?.has(linkKey('a:web', 'a:server'))).toBe(true);
    expect(links?.has(linkKey('a:server', 't:orders'))).toBe(true);
    expect(cardFor('f:web/page.ts', chains.get('f:web/page.ts'), new Set(['a:web']))).toBe('a:web');
    expect(cardFor('f:other.ts', undefined, new Set(['a:web']))).toBe('');
  });

  it('keeps every step that lies inside a shared card: the card lists the numbers of all of them', () => {
    const deeper = new Map([...chains, ['f:web/api.ts', ['', 'a:web']], ['f:web/store.ts', ['', 'a:web']]]);
    const flow = create(ArchitectureFlowSchema, { id: 'screen', steps: [
      { itemId: 'f:web/page.ts' },
      { itemId: 'f:web/api.ts', basis: ArchitectureBasis.OBSERVED, linkKind: ArchitectureLinkKind.CALL },
      { itemId: 'f:server/api.go', basis: ArchitectureBasis.OBSERVED, linkKind: ArchitectureLinkKind.HTTP },
      { itemId: 'f:web/store.ts', basis: ArchitectureBasis.OBSERVED, linkKind: ArchitectureLinkKind.HTTP },
    ] });
    const first = marksFor(flowPointers(flow), 0, deeper, board, 'step', true);
    expect(first.marks.get('a:web')).toEqual({ tone: 'current', order: 1, also: [2, 4] });
    const second = marksFor(flowPointers(flow), 1, deeper, board, 'step', true);
    expect(second.marks.get('a:web')).toEqual({ tone: 'current', order: 2, also: [1, 4] });
    const third = marksFor(flowPointers(flow), 2, deeper, board, 'step', true);
    expect(third.marks.get('a:web')).toEqual({ tone: 'step', order: 1, also: [2, 4] });
    expect(third.marks.get('a:server')).toEqual({ tone: 'current', order: 3 });
  });

  it('marks the items of an answer as a set, and as a path when the answer is a walkthrough', () => {
    const answer = create(ArchitectureAnswerSchema, { id: 'answer-1', items: [{ itemId: 'f:web/page.ts', note: 'starts here' }, { itemId: 't:orders' }] });
    const set = marksFor(answerPointers(answer), -1, chains, board, 'answer', false);
    expect(set.marks.get('a:web')).toEqual({ tone: 'answer', order: 1, note: 'starts here' });
    expect(set.marks.get('t:orders')).toEqual({ tone: 'answer', order: 2 });
    expect(set.links).toBeUndefined();
    const path = marksFor(answerPointers({ ...answer, walkthrough: true }), 0, chains, board, 'answer', true);
    expect(path.marks.get('a:web')?.tone).toBe('current');
    expect(path.links?.has(linkKey('a:web', 't:orders'))).toBe(true);
  });

  it('says how a step is reached and when it crosses a process boundary', () => {
    const flow = create(ArchitectureFlowSchema, { steps: [
      { itemId: 'a', process: 'website' },
      { itemId: 'b', basis: ArchitectureBasis.OBSERVED, linkKind: ArchitectureLinkKind.RPC, crossesProcess: true, process: 'server' },
      { itemId: 'c', basis: ArchitectureBasis.INFERRED, linkKind: ArchitectureLinkKind.STORE_WRITE },
      { itemId: 'd' },
    ] });
    expect(stepReach(flow.steps[0]!, 0).tone).toBe('first');
    expect(stepReach(flow.steps[1]!, 1)).toEqual({ tone: 'observed', text: 'Reached by a remote call. The scan observed this connection in the source.' });
    expect(stepReach(flow.steps[2]!, 2).text).toBe('Reached by a write to a store. This connection is inferred, and the scan did not find it in the source.');
    expect(stepReach(flow.steps[3]!, 3).tone).toBe('gap');
    expect(crossingText(flow.steps, 1)).toBe('This step crosses a process boundary, from website to server.');
    expect(crossingText(flow.steps, 2)).toBe('');
  });
});

describe('the list of Design pages', () => {
  it('holds Architecture as a built-in page, offered when the server answers Architecture', async () => {
    const api = await import('../src/server/api');
    const { store } = await import('../src/lib');
    const { emptyState } = await import('../src/data');
    store.state = emptyState() as never;
    const offers = vi.spyOn(api, 'offers');
    const { DESIGN_PAGES, designPages } = await import('../src/screens/architecture/design-pages');
    const place = { id: 'repository:repo', repo: 'repo' } as never;
    expect(DESIGN_PAGES.map((page) => page.id)).toContain('architecture');
    offers.mockReturnValue(false);
    expect(designPages(place).map((page) => page.id)).not.toContain('architecture');
    offers.mockImplementation((name) => name === 'lgtm.v1.ArchitectureService');
    const pages = designPages(place);
    expect(pages.map((page) => page.id)).toEqual(['architecture']);
    expect(pages[0]!.label()).toBe('Architecture');
    expect(pages[0]!.hidesRowInFocus).toBe(true);
    offers.mockRestore();
  });
});

describe('how far the agent got', () => {
  const info = (fields: Parameters<typeof create<typeof ArchitectureGraphInfoSchema>>[1]) => create(ArchitectureGraphInfoSchema, fields);
  it('uses the review flag when a graph has no analysis and never calls it incomplete', () => {
    const blueprint = info({ blueprint: true, agentReviewed: true });
    expect(analysisOf(blueprint)).toBe(ArchitectureAnalysis.COMPLETE);
    expect(incompleteView(blueprint)).toBeNull();
    expect(analysisOf(info({ agentReviewed: true }))).toBe(ArchitectureAnalysis.COMPLETE);
    expect(analysisOf(info({ agentReviewed: false }))).toBe(ArchitectureAnalysis.SCAN_ONLY);
    expect(incompleteView(info({ agentReviewed: true }))).toBeNull();
    expect(freshnessView(info({ agentReviewed: true }), undefined).lines).toContain('The agent reviewed the boundaries.');
  });
  it('names a folder map and a partial map with the reason of the server', () => {
    const folders = info({ analysis: ArchitectureAnalysis.FOLDERS, incompleteSentence: 'The agent could not start on the chosen runner and account.' });
    expect(incompleteView(folders)).toEqual({ title: 'Folder map available · Analysis incomplete', sentence: 'The agent could not start on the chosen runner and account.' });
    const partial = info({ analysis: ArchitectureAnalysis.PARTIAL, agentReviewed: true, descriptionsDone: 120, descriptionsRequired: 450, incompleteSentence: '330 of 450 important files and routes still have no accepted description.' });
    expect(incompleteView(partial)?.title).toBe('Map available · Descriptions incomplete');
    expect(freshnessView(partial, undefined).lines).toContain('The agent drew the boundaries and described 120 of 450 important files and routes.');
    expect(incompleteView(info({ analysis: ArchitectureAnalysis.COMPLETE, agentReviewed: true }))).toBeNull();
  });
});
