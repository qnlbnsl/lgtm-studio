import { StudioServer } from '../host/runtime';
import { architectureWorkspace, architectureSample, type WorkspaceOptions } from '../../../client/ui/e2e/support/studio/architecture-workspace';
import type { SampleArchitecture } from '../../../client/ui/e2e/support/studio/architecture';
import { create, type DescMethod } from '@bufbuild/protobuf';
import { Code, ConnectError } from '@connectrpc/connect';
import { ArchitectureJobStage, ArchitectureFailureKind, ArchitectureCorrectionKind, ArchitectureService } from '@lgtm/api/architecture';
import { RunnerService } from '@lgtm/api/runners';
import { FileService, FileKind, RepositorySetupRead } from '@lgtm/api/checkouts';
import { AgentService } from '@lgtm/api/agents';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { sha256 } from '../../../client/ui/src/secure-context';

export { architectureWorkspace, architectureSample };
export type ArchitectureControl = SampleArchitecture['control'];
export type MapState = 'start' | 'map' | 'running' | 'runner-offline' | 'loading' | 'error' | 'failed' | 'cancelled' | 'new-blueprint' | 'incomplete' | 'stale' | 'offline' | 'refreshing' | 'item' | 'connection' | 'item-menu' | 'search' | 'filters' | 'conversation' | 'tour' | 'flow' | 'answer' | 'export-page' | 'export-json' | 'flows' | 'screens' | 'entries' | 'changes' | 'findings' | 'coverage' | 'history' | 'corrections';

/** Calls the same local fixture implementations that answer the page, before it mounts. */
export function fixtureCalls(sample: ReturnType<typeof architectureWorkspace>) {
  const implementations = new Map<string, Function>();
  const collector: any = {
    rpc(method: DescMethod, implementation: Function) { implementations.set(method.name, implementation); },
    service(service: any, implementationsByName: any) {
      for (const method of service.methods) if (implementationsByName[method.localName]) collector.rpc(method, implementationsByName[method.localName]);
    },
  };
  sample.routes(collector);
  let serial = 0;
  return async (method: DescMethod, request: any) => implementations.get(method.name)!(create(method.input, request), {
    requestHeader: new Headers({ 'Lgtm-Request-Key': 'sample-' + ++serial }), signal: new AbortController().signal,
  });
}

export async function designMap(state: MapState = 'map', options: WorkspaceOptions = {}) {
  // Keep the plain map plain on a new browser too; the tour page sets its own route.
  localStorage.setItem('lgtm-mock:architecture.toured', JSON.stringify([architectureSample.saved.id, architectureSample.fresh.id]));
  localStorage.setItem('lgtm-mock:architecture.technical', 'false');
  const sample = architectureWorkspace({ ...options, stepMs: 0 });
  const call = fixtureCalls(sample);
  const fresh = ['start', 'runner-offline', 'loading', 'error', 'running', 'failed', 'cancelled', 'new-blueprint', 'incomplete'].includes(state);
  const repositoryId = fresh ? architectureSample.fresh.id : architectureSample.saved.id;
  if (state === 'failed') sample.control.failNext(ArchitectureFailureKind.SCAN, 'The invented checkout could not be scanned. Retry the analysis.');
  if (state === 'incomplete') sample.control.set({ describing: true });
  if (['running', 'failed', 'cancelled', 'incomplete', 'refreshing'].includes(state)) {
    await call(ArchitectureService.method.startArchitectureAnalysis, {
      repositoryId, refresh: state === 'refreshing', checkout: { place: { case: 'folderId', value: 'folder-' + repositoryId } }, useAgent: true, ...architectureSample.account,
    });
    sample.control.advance(2);
    if (state === 'failed') sample.control.advance(100);
    if (state === 'incomplete') {
      for (let i = 0; i < 100 && sample.control.state(repositoryId).job?.stage !== ArchitectureJobStage.DESCRIBING; i++) sample.control.advance();
    }
    if (state === 'cancelled' || state === 'incomplete') await call(ArchitectureService.method.cancelArchitectureAnalysis, { jobId: sample.control.state(repositoryId).job!.id });
  }
  if (state === 'stale') sample.control.stale(repositoryId);
  if (state === 'offline' || state === 'runner-offline') sample.control.set({ runnerOffline: true });
  if (state === 'history') sample.control.saveSample(repositoryId);
  if (state === 'corrections') await call(ArchitectureService.method.saveArchitectureCorrection, { repositoryId, correction: { kind: ArchitectureCorrectionKind.NOTE, itemId: 'a:web', text: 'The sample shop team starts an import here.' } });
  if (state === 'conversation' || state === 'answer') {
    await call(ArchitectureService.method.askArchitecture, { repositoryId, text: 'How is an import approved?', itemIds: [] });
    sample.control.advance(2);
    if (state === 'answer') {
      const answer = sample.control.state(repositoryId).answers[0];
      location.hash = '/r/' + repositoryId + '/design/architecture?answer=' + answer.id + '&one=1';
    }
  }
  const server = architectureServer(sample, state);
  Object.assign(window, { architectureMockup: { sample, call, control: sample.control, state } });
  return server;
}

/** Shares the sample transport, browser fallbacks and reply scheduling with combined-map pages. */
export function architectureServer(sample: ReturnType<typeof architectureWorkspace>, state: MapState = 'map') {
  const call = fixtureCalls(sample);
  const server = new StudioServer([])
    .answer(RunnerService.method.listRunnerInvitations, () => ({ invitations: [] }))
    .use(router => {
      // The two transport states deliberately answer without an initial state, or with a known error.
      const rpc = (method: DescMethod, implementation: any) => {
        if (method === ArchitectureService.method.watchArchitecture && state === 'loading') {
          implementation = async function* (_: any, context: any) {
            if (!context.signal.aborted) await new Promise<void>(resolve => context.signal.addEventListener('abort', () => resolve(), { once: true }));
          };
        }
        if (method === ArchitectureService.method.watchArchitecture && state === 'error') {
          implementation = async function* () {
            throw new ConnectError('The invented map record is unavailable. Try opening Architecture again.', Code.Unavailable);
          };
        }
        if (method === FileService.method.readFile) {
          implementation = async ({ checkout, path, offset }: any) => {
            // Search uses the fixture's checkout validation, offline refusal and tracked-file list.
            const found = await call(FileService.method.searchFiles, { checkout, query: path });
            const repositoryId = checkout?.place?.value?.slice('folder-'.length);
            const text = sample.sourceOf(repositoryId, path);
            if (text === undefined || !found.paths.includes(path)) throw new ConnectError('The file does not exist.', Code.NotFound);
            const all = new TextEncoder().encode(text);
            const data = all.slice(Number(offset), Number(offset) + 1024 * 1024);
            return { details: { size: BigInt(all.length), mediaType: 'text/plain; charset=utf-8', kind: FileKind.TEXT,
              sha256: sha256(all), readOnly: true, modifiedAt: timestampFromMs(Date.now()) },
              data, more: Number(offset) + data.length < all.length };
          };
        }
        if ((method === ArchitectureService.method.askArchitecture || method === AgentService.method.sendMessage)
          && state !== 'running' && state !== 'refreshing') {
          const original = implementation;
          implementation = async (request: any, context: any) => {
            const reply = await original(request, context);
            sample.control.advance(2);
            return reply;
          };
        }
        if (method === FileService.method.repositorySetup) {
          const original = implementation;
          implementation = async (request: any, context: any) => {
            if (request.action) return original(request, context);
            const place = request.checkout?.place;
            const repositoryId = typeof place?.value === 'string' && place.value.startsWith('folder-') ? place.value.slice('folder-'.length) : '';
            const { checkouts } = await call(FileService.method.listCheckouts, { repositoryId });
            if (!checkouts.some((one: any) => one.ref?.place?.case === place?.case && one.ref?.place?.value === place?.value)) {
              throw new ConnectError('The checkout is not known.', Code.NotFound);
            }
            // Every setup read scans on the runner, including setupOnly reads.
            if (sample.control.switches().runnerOffline) throw new ConnectError('The machine is not connected.', Code.Unavailable);
            const reply = await original(request, context);
            const commit = reply.inventory.head;
            const summary = 'An invented catalogue workspace with a website, request service and import worker.';
            return { ...reply, state: 'ready', commit, summary, mainCheckout: true,
              inventory: { ...reply.inventory, setupRead: RepositorySetupRead.VALID, summary } };
          };
        }
        router.rpc(method as any, implementation);
      };
      sample.routes({ ...router, rpc, service(service: any, implementations: any) {
        for (const method of service.methods) if (implementations[method.localName]) rpc(method, implementations[method.localName]);
      } } as any);
      return router.handlers.map(handler => handler.method);
    });
  return server;
}

/** Waits for real product controls; state setup never changes their implementation. */
export async function waitFor(selector: string): Promise<HTMLElement> {
  for (let i = 0; i < 200; i++) {
    const element = document.querySelector<HTMLElement>(selector);
    if (element) return element;
    await new Promise(resolve => setTimeout(resolve, 25));
  }
  throw new Error('The sample did not render ' + selector);
}

export async function openMapState(state: MapState) {
  document.documentElement.dataset.state = state;
  if (state === 'incomplete') {
    await waitFor('.archb-card');
    (await waitFor('.arch-head-more > button')).click();
  }
  if (state === 'new-blueprint') (await waitFor('.arch-plan-offer button')).click();
  if (state === 'filters') (await waitFor('.archb-filter > button')).click();
  if (state === 'item-menu') {
    const card = await waitFor('[data-card="a:web"]');
    const box = card.getBoundingClientRect();
    card.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: box.left + 30, clientY: box.top + 30 }));
  }
  if (state === 'search') {
    (await waitFor('.archb-search > button')).click();
    const input = await waitFor('[data-archb-search]') as HTMLInputElement;
    input.value = 'import'; input.dispatchEvent(new Event('input', { bubbles: true })); input.focus();
    await waitFor('.archb-search-pop [role="option"]');
  }
  if (state === 'export-page' || state === 'export-json') {
    await waitFor('.archb-card');
    (await waitFor('button[aria-label="Export"]')).click();
    const wanted = state === 'export-page' ? 'Page for any browser' : 'JSON';
    await waitFor('[role="menuitem"]');
    const item = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find(el => el.textContent?.startsWith(wanted));
    if (!item) throw new Error('Missing export control: ' + wanted);
    item.click(); await waitFor('[role="dialog"]');
  }
}
