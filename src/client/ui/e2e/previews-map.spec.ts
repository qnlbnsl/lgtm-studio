// Previews and the Architecture tab on a server (item s2-rest-G-W of docs/specs/2026-12-02-rest-of-the-website-design.md).
//
// The website is the real build. A fixture server answers the watches that a project and a repository need, and
// PreviewService and FileService from records in memory. A second loopback server stands in for a display port: it
// serves a frame's page when the request carries the frame's key, sets a cookie, and serves the page's script only
// with that cookie. The paired checks G1 to G4 run the real server and runner; these checks cover the website's half.
//
// The owner decided on 2026-12-15 that Architecture opens on demand. This file checks only how the tab sits in the
// Design view: the view does not call ArchitectureService until the tab is opened, and the opened tab only follows the
// saved state. The page itself is checked in architecture-start.spec.ts and architecture-graph.spec.ts.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import { equals } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ArchitectureService } from '@lgtm/api/architecture';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { FileService } from '@lgtm/api/checkouts';
import { PreviewSchema, PreviewService, PreviewState, type Preview } from '@lgtm/api/preview';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = { id: 'pm-machine', name: 'Preview machine', state: RunnerState.ONLINE, agentLimit: 4, runsAgents: true, runsPreviews: true };
const other = { id: 'pm-other', name: 'Second machine', state: RunnerState.ONLINE, agentLimit: 4, runsAgents: true, runsPreviews: true };
const sharing = { ...other, id: 'pm-sharing', name: 'Site host', runsAgents: false };
const agentOnly = { ...other, id: 'pm-agent', name: 'Agent host', runsPreviews: false };
const folder = { id: 'pm-folder', runnerId: machine.id, resolvedPath: '/fixture/pm' };
const repository = { id: 'pm-repo', name: 'Preview repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'pm-project', name: 'Preview project', leadAgentId: 'pm-lead', repositoryId: repository.id, folderId: folder.id, runnerId: machine.id };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const root = `/p/${project.id}`;

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

interface Call { method: string; key: string | null; body: Record<string, unknown> }

// The stand-in of a display port. The key passes once and sets a cookie; the script needs the cookie.
async function displayPort() {
  const keys = new Set<string>();
  // The end of each key's lease on a clock that the test moves. A key without one does not end.
  const lease = { now: 0, ends: new Map<string, number>() };
  const seen: { path: string; cookie: string }[] = [];
  const server = createServer((request: IncomingMessage, response: ServerResponse) => {
    const url = new URL(request.url ?? '/', 'http://127.0.0.1');
    const cookie = request.headers.cookie ?? '';
    seen.push({ path: url.pathname, cookie });
    const key = url.searchParams.get('lgtm_frame');
    const passed = key && keys.has(key) ? key : /lgtm_pass=(\w+)/.exec(cookie)?.[1];
    if (!passed || !keys.has(passed) || (lease.ends.get(passed) ?? Infinity) <= lease.now) { response.writeHead(404).end(); return; }
    if (key) response.setHeader('Set-Cookie', `lgtm_pass=${key}; Path=/; HttpOnly; SameSite=Lax`);
    if (url.pathname === '/file.txt') { response.writeHead(200, { 'Content-Disposition': 'attachment; filename=file.txt' }).end('file'); return; }
    if (url.pathname === '/sign-in') {
      response.writeHead(200, { 'Content-Type': 'text/html', 'X-Frame-Options': 'DENY', 'Cross-Origin-Opener-Policy': 'same-origin' }).end('<!doctype html><title>Sign in</title><a href="/">Continue</a>');
      return;
    }
    if (url.pathname === '/app.js') {
      response.writeHead(200, { 'Content-Type': 'text/javascript' }).end("document.getElementById('said').textContent = 'The script ran.';");
    } else {
      response.writeHead(200, { 'Content-Type': 'text/html' }).end('<!doctype html><title>Product</title><h1>Product page</h1><p id="said"></p><button onclick="this.textContent = confirm(\'Delete?\')">Delete</button><a href="/file.txt" download>Download</a><a href="/sign-in">Sign in</a><script src="/app.js"></script>');
    }
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));
  const origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  return {
    origin, keys, seen, lease,
    stop: () => new Promise<void>((done) => { server.closeAllConnections(); server.close(() => done()); }),
  };
}

type Display = Awaited<ReturnType<typeof displayPort>>;

function fixture(display: Display) {
  const calls: Call[] = [];
  const state = {
    offered: true, frames: 0, offline: false, refusal: '', expired: '',
    finding: Promise.resolve(), starting: Promise.resolve(),
    candidates: [
      { name: 'Website', command: 'pnpm --filter website dev', port: 5173, runnerId: machine.id, scriptDigest: 'a'.repeat(64) },
      { name: 'Docs', command: 'pnpm --filter docs dev', port: 4321, runnerId: machine.id, scriptDigest: 'b'.repeat(64) },
    ],
  };
  const previews = new Map<string, Preview[]>();
  const startReceipts = new Set<string>();
  const listeners = new Set<() => void>();
  const changed = () => { for (const l of listeners) l(); };
  const openWatches = new Set<AbortController>();
  const placeOf = (r: { projectId: string; repositoryId: string }) => r.repositoryId ? 'r:' + r.repositoryId : 'p:' + r.projectId;
  const preview = (place: string, p: Partial<Preview> & { id: string; name: string }) => ({
    projectId: place.startsWith('p:') ? place.slice(2) : '', repositoryId: place.startsWith('r:') ? place.slice(2) : '',
    command: 'pnpm dev', port: 5173, runnerId: machine.id, runnerName: machine.name, branch: place.startsWith('r:') ? 'main' : 'lgtm/preview-project',
    state: PreviewState.STOPPED, error: '', ...p,
  }) as Preview;
  previews.set('p:' + project.id, [
    preview('p:' + project.id, { id: 'pv-web', name: 'Website' }),
    preview('p:' + project.id, { id: 'pv-docs', name: 'Docs', command: 'pnpm docs', port: 4000, state: PreviewState.FAILED, error: 'Error: listen EADDRINUSE 4000' }),
  ]);
  previews.set('r:' + repository.id, [preview('r:' + repository.id, { id: 'pv-main', name: 'Main site', command: 'make serve', port: 8000 })]);
  const find = (id: string) => [...previews.values()].flat().find((p) => p.id === id);
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    const key = context.requestHeader.get('Lgtm-Request-Key');
    calls.push({ method, key, body });
    return key;
  };
  const frame = (path: string) => {
    const key = `key${++state.frames}`;
    display.keys.add(key);
    return { id: `frame-${state.frames}`, relayPath: '/frames/' + 'k'.repeat(52) + '/', url: `${display.origin}${path}?lgtm_frame=${key}`, expiresAt: timestampFromMs(Date.now() + 600_000) };
  };
  const previewsByFrame = new Map<string, ReturnType<typeof frame>>();
  async function* watch<T>(signal: AbortSignal, read: () => T) {
    let wake = () => {};
    const listener = () => wake();
    listeners.add(listener);
    try {
      while (!signal.aborted) {
        const next = new Promise<void>((done) => { wake = done; });
        yield read();
        await Promise.race([next, untilAborted(signal)]);
      }
    } finally { listeners.delete(listener); }
  }

  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, ...(state.offered ? [PreviewService.typeName, FileService.typeName, ArchitectureService.typeName] : [])],
    }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      for await (const offline of watch(signal, () => state.offline)) {
        const current = { ...machine, state: offline ? RunnerState.OFFLINE : RunnerState.ONLINE };
        yield { change: { case: 'all', value: { runners: [current, other, sharing, agentOnly] } } };
      }
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [repository] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [project] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [lead] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchHarnessChoices, async function* () {
      yield { change: { case: 'all', value: { choices: [] } } };
    });
    for (const method of [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts, AgentService.method.watchThread]) {
      controlledAgentWatch(method).register(router);
    }

    router.service(PreviewService, {
      async *watchPreviews(request, context) {
        record('watchPreviews', { requestHeader: new Headers() } as HandlerContext, { projectId: request.projectId, repositoryId: request.repositoryId });
        let previous: Preview[] | undefined;
        const ended = new AbortController();
        openWatches.add(ended);
        context.signal.addEventListener('abort', () => openWatches.delete(ended), { once: true });
        const signal = AbortSignal.any([context.signal, ended.signal]);
        for await (const current of watch(signal, () => (previews.get(placeOf(request)) ?? []).map((p) => ({ ...p })))) {
          if (!previous) {
            yield { change: { case: 'all', value: { previews: current } } };
          } else {
            // The server publishes the stopped products before the one it launches.
            for (const p of current.toSorted((a, b) => Number(a.state === PreviewState.STARTING) - Number(b.state === PreviewState.STARTING))) {
              const old = previous.find((old) => old.id === p.id);
              if (!old || !equals(PreviewSchema, old, p)) yield { change: { case: 'saved', value: p } };
            }
            for (const p of previous) {
              if (!current.some((item) => item.id === p.id)) yield { change: { case: 'removedId', value: p.id } };
            }
          }
          previous = current;
        }
        // A watch that the server ends, as it ends one whose caller fell behind.
        if (ended.signal.aborted && !context.signal.aborted) throw new ConnectError('The watch fell behind.', Code.Aborted);
      },
      findPreviews: async (request, context) => {
        record('findPreviews', context, { projectId: request.projectId, repositoryId: request.repositoryId });
        await state.finding;
        if (state.offline) throw new ConnectError('Machine offline.', Code.Unavailable);
        if (previews.get(placeOf(request))?.length) return {};
        const saved = request.projectId ? previews.get('r:' + repository.id) : undefined;
        if (saved?.length) return { candidates: saved.map(({ name, command, port, runnerId, useRunningSite }) =>
          ({ name, command, port, runnerId: useRunningSite ? runnerId : machine.id, useRunningSite })) };
        return { candidates: state.candidates };
      },
      startFoundPreviews: async (request, context) => {
        const key = record('startFoundPreviews', context, { projectId: request.projectId, repositoryId: request.repositoryId, candidates: request.candidates });
        const place = placeOf(request);
        await state.starting;
        if (state.refusal) throw new ConnectError(state.refusal, Code.FailedPrecondition);
        if (key && startReceipts.has(key)) return {};
        if (key) startReceipts.add(key);
        if (previews.get(place)?.length) return {};
        previews.set(place, request.candidates.map(({ name, command, port, runnerId, useRunningSite }, i) => preview(place, {
          id: `pv-${place}-found-${i}`, name, command, port, runnerId, useRunningSite, state: i ? PreviewState.STOPPED : PreviewState.STARTING,
        })));
        changed();
        return {};
      },
      savePreview: (request, context) => {
        record('savePreview', context, { id: request.id, projectId: request.projectId, repositoryId: request.repositoryId, name: request.name, command: request.command, useRunningSite: request.useRunningSite, port: request.port, runnerId: request.runnerId });
        const place = placeOf(request);
        const list = previews.get(place) ?? [];
        if (list.some((p) => p.name === request.name && p.id !== request.id)) throw new ConnectError(`The project already has a preview named ${request.name}.`, Code.AlreadyExists);
        const client = [machine, other, sharing, agentOnly].find((m) => m.id === request.runnerId) ?? machine;
        const saved = request.id
          ? Object.assign(list.find((p) => p.id === request.id)!, { name: request.name, command: request.command, useRunningSite: request.useRunningSite, port: request.port, runnerId: client.id, runnerName: client.name })
          : preview(place, { id: `pv-${list.length + 1}-new`, name: request.name, command: request.command, useRunningSite: request.useRunningSite, port: request.port, runnerId: client.id, runnerName: client.name });
        if (!request.id) list.push(saved);
        previews.set(place, list);
        changed();
        return { preview: saved };
      },
      removePreview: (request, context) => {
        record('removePreview', context, { id: request.id });
        for (const [place, list] of previews) previews.set(place, list.filter((p) => p.id !== request.id));
        changed();
        return {};
      },
      startPreview: (request, context) => {
        const key = record('startPreview', context, { id: request.id });
        if (key && startReceipts.has(key)) return {};
        if (key) startReceipts.add(key);
        Object.assign(find(request.id)!, { state: PreviewState.STARTING, error: '' });
        changed();
        return {};
      },
      stopPreview: (request, context) => {
        record('stopPreview', context, { id: request.id });
        Object.assign(find(request.id)!, { state: PreviewState.STOPPED });
        changed();
        return {};
      },
      openPreview: (request, context) => {
        record('openPreview', context, { id: request.id, frameId: request.frameId, ownTab: request.ownTab, externalBrowser: request.externalBrowser });
        if (request.frameId && state.expired === request.frameId) throw new ConnectError('The preview frame has ended.', Code.NotFound);
        const opened = request.frameId ? previewsByFrame.get(request.frameId)! : frame('/');
        display.lease.ends.set(new URL(opened.url).searchParams.get('lgtm_frame')!, display.lease.now + 600_000);
        previewsByFrame.set(opened.id, opened);
        return { frame: opened };
      },
      releasePreview: (request, context) => { record('releasePreview', context, { id: request.id }); return {}; },
    });

    router.rpc(FileService.method.listCheckouts, request => ({
      checkouts: [{ ref: { place: { case: 'folderId', value: request.repositoryId || request.projectId } }, label: 'Checkout' }],
    }));
    // The repository page asks which setup files a checkout holds. That call belongs to the import, not to Architecture.
    router.rpc(FileService.method.repositorySetup, (request, context) => {
      record('setup', context, { id: request.checkout?.place.value });
      return { inventory: { files: 2, components: [
        { name: 'Website', examples: ['runner.ts'], files: 1, dependencies: ['Core'] },
        { name: 'Core', examples: ['core.ts'], files: 1 },
      ] } };
    });
    // Architecture answers only its watch here, with a repository that has no graph and no job.
    // Every other method of the service is missing, so a call that the page should not make fails loudly.
    router.rpc(ArchitectureService.method.watchArchitecture, async function* (request, context) {
      record('watchArchitecture', context, { id: request.repositoryId });
      yield { change: { case: 'all', value: { states: [{ repositoryId: request.repositoryId }] } } };
      await untilAborted(context.signal);
    });
  }
  return {
    routes, calls, state, previews,
    reconnect() { state.offline = false; changed(); },
    callsOf: (method: string) => calls.filter((c) => c.method === method),
    setPreview(id: string, change: Partial<Preview>) { Object.assign(find(id)!, change); changed(); },
    /** Ends every open previews watch, and changes the previews of a place while no watch is open. */
    endPreviewWatches(place: string, next: (list: Preview[], make: typeof preview) => Preview[]) {
      for (const ended of openWatches) ended.abort();
      openWatches.clear();
      previews.set(place, next(previews.get(place) ?? [], preview));
    },
  };
}

type Fixture = ReturnType<typeof fixture>;
const designTest = test.extend<{ site: { origin: string; server: Fixture; display: Display; sent(service: string): string[] } }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const display = await displayPort();
    try {
      const server = fixture(display);
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: server.routes });
      try {
        const allowed = new Set([web.origin, peer.origin, display.origin]);
        // Every call of the page to the server, as the browser sent it, so a check can count the calls of one service.
        const sent: string[] = [];
        page.on('request', (request) => {
          const url = new URL(request.url());
          if (url.origin === peer.origin && url.pathname.startsWith('/lgtm.v1.') && request.method() !== 'OPTIONS') sent.push(url.pathname.slice('/lgtm.v1.'.length));
        });
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({
          origin: web.origin, server, display,
          sent: (service) => sent.filter((path) => path.startsWith(service + '/')).map((path) => path.slice(service.length + 1)),
        });
      } finally {
        await peer.stop();
      }
    } finally {
      await display.stop();
      await web.stop();
    }
  },
});
designTest.use({ ignoreHTTPSErrors: true });
designTest.beforeEach(({}, info) => {
  designTest.skip(info.project.name === 'phone', 'The phone draws the same pages; the desktop run covers the calls.');
});

const toast = (page: Page) => page.locator('.toasts');
const designRow = (page: Page) => page.getByRole('navigation', { name: 'Design views', ...exact });
const startPanel = (page: Page) => page.getByRole('form', { name: 'Draw the Architecture of this repository', ...exact });
const keyed = (call: Call | undefined) => expect(call?.key, `${call?.method} carries a request key.`).toMatch(/^[0-9a-f]{32}$/);

designTest('the website Design view shows Previews and Architecture when the server offers them, and says not connected otherwise', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/design`);
  // The row holds only the pages that the server answers, and the first of them opens.
  await expect(designRow(page).getByRole('link')).toHaveText(['Previews', 'Architecture']);
  await expect(designRow(page).getByRole('link', { name: 'Previews', ...exact })).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('.bw-pick')).toContainText('Website');
  // The Design view with the Architecture tab unopened asks ArchitectureService nothing (decision of 2026-12-15).
  await page.waitForTimeout(400);
  expect(site.sent('ArchitectureService')).toEqual([]);
  expect(site.server.callsOf('watchArchitecture')).toEqual([]);
  // Opening the tab follows the saved state, and offers to draw the repository. It starts nothing.
  await designRow(page).getByRole('link', { name: 'Architecture', ...exact }).click();
  await expect(startPanel(page)).toBeVisible();
  expect(site.sent('ArchitectureService')).toEqual(['WatchArchitecture']);
  // Settings has a Previews page.
  await page.goto(`${site.origin}/#${root}/settings`);
  await expect(page.getByRole('navigation', { name: 'Settings pages', ...exact }).getByRole('link', { name: 'Previews', ...exact })).toBeVisible();
  // A server without the two services keeps the view, and says that it is not connected.
  site.server.state.offered = false;
  await page.goto(`${site.origin}/#${root}/design/browser`);
  await page.reload();
  await expect(page.getByText(/not connected/i).first()).toBeVisible();
  await expect(page.locator('.bw-pick')).toHaveCount(0);
});

designTest.describe('Previews without saved products', () => {
  designTest.describe.configure({ mode: 'parallel' });
  for (const [place, base] of [['project', root], ['repository', '/r/' + repository.id]] as const) {
    const target = place === 'project' ? { projectId: project.id, repositoryId: '' } : { projectId: '', repositoryId: repository.id };
    const key = place === 'project' ? 'p:' + project.id : 'r:' + repository.id;

    designTest(`${place} starts only the first product once and offers the rest in the menu`, async ({ page, site }) => {
      const { server } = site;
      server.previews.clear();
      const finding = Promise.withResolvers<void>();
      const starting = Promise.withResolvers<void>();
      server.state.finding = finding.promise;
      server.state.starting = starting.promise;
      await page.goto(`${site.origin}/#${base}/design/previews`);
      await expect.poll(() => server.callsOf('findPreviews').map(c => c.body)).toEqual([target]);
      await expect(page.locator('.bw[aria-busy=true]')).toBeEmpty();
      finding.resolve();

      const start = page.getByRole('button', { name: 'Start previews', ...exact });
      await expect(start).toBeVisible();
      await expect(page.locator('.bw-none .mono.muted')).toHaveText('pnpm --filter website dev');
      await expect(page.getByText('No previews', exact)).toHaveCount(0);
      expect(server.previews.size).toBe(0);
      await start.evaluate((button: HTMLButtonElement) => { button.click(); button.click(); });
      await expect(start).toBeDisabled();
      await expect.poll(() => server.callsOf('startFoundPreviews').length).toBe(1);
      starting.resolve();
      await expect(page.getByText('Starting Website', exact)).toBeVisible();
      const calls = server.callsOf('startFoundPreviews');
      expect(calls).toHaveLength(1);
      keyed(calls[0]);
      expect(calls[0]!.body).toMatchObject({ ...target, candidates: server.state.candidates });
      const list = server.previews.get(key)!;
      expect(list.map(item => item.state)).toEqual([PreviewState.STARTING, PreviewState.STOPPED]);
      server.setPreview(list[0]!.id, { state: PreviewState.RUNNING });
      await expect(page.frameLocator('iframe.bw-frame').getByRole('heading', { name: 'Product page', ...exact })).toBeVisible();
      await page.locator('button.bw-pick').click();
      await page.getByRole('menuitemradio', { name: /Docs/ }).click();
      await expect(page.getByText('Docs is not running', exact)).toBeVisible();
    });

    designTest(`${place} refreshes on reconnect and return, and selects the starting product after reload`, async ({ page, site }) => {
      const { server } = site;
      server.previews.clear();
      server.state.offline = true;
      await page.goto(`${site.origin}/#${base}/design/previews`);
      await expect(page.getByText('No previews', exact)).toBeVisible();
      server.reconnect();
      await expect(page.locator('.bw-none .mono')).toHaveText('pnpm --filter website dev');
      server.state.candidates[0]!.command = 'pnpm --filter website start';
      // The click that brings the window back must still find the button.
      expect(await page.evaluate(async () => {
        const button = document.querySelector('.bw-none .btn.primary');
        window.dispatchEvent(new Event('focus'));
        const kept: boolean[] = [];
        for (let i = 0; i < 20; i++) { await new Promise(requestAnimationFrame); kept.push(!!button?.isConnected); }
        return kept.every(Boolean);
      })).toBe(true);
      await expect(page.locator('.bw-none .mono')).toHaveText('pnpm --filter website start');
      await page.getByRole('button', { name: 'Start previews', ...exact }).click();
      await expect(page.getByText('Starting Website', exact)).toBeVisible();
      server.previews.get(key)!.reverse();
      await page.reload();
      await expect(page.getByText('Starting Website', exact)).toBeVisible();
      expect(server.callsOf('startFoundPreviews')).toHaveLength(1);
    });

    designTest(`${place} starts the offer shown at press time even if focus refreshes it`, async ({ page, site }) => {
      const { server } = site;
      server.previews.clear();
      const shown = structuredClone(server.state.candidates);
      server.state.refusal = 'The preview command changed since it was shown.';
      await page.goto(`${site.origin}/#${base}/design/previews`);
      const start = page.getByRole('button', { name: 'Start previews', ...exact });
      const command = page.locator('.bw-none .mono');
      await expect(command).toHaveText(shown[0]!.command);
      if (place === 'project') {
        await start.hover();
        await page.mouse.down();
      } else {
        await start.focus();
        await page.keyboard.down('Space');
      }
      server.state.candidates[0]!.command = 'pnpm --filter website start';
      await page.evaluate(() => window.dispatchEvent(new Event('focus')));
      await expect(command).toHaveText(server.state.candidates[0]!.command);
      if (place === 'project') await page.mouse.up();
      else await page.keyboard.up('Space');
      await expect(page.locator('.toasts')).toContainText(server.state.refusal);
      expect(server.callsOf('startFoundPreviews')[0]!.body).toMatchObject({ ...target, candidates: shown });
      await expect(command).toHaveText(server.state.candidates[0]!.command);
    });

    designTest(`${place} keeps the offer if the machine cannot answer on focus`, async ({ page, site }) => {
      site.server.previews.clear();
      await page.goto(`${site.origin}/#${base}/design/previews`);
      const command = page.locator('.bw-none .mono');
      await expect(command).toHaveText('pnpm --filter website dev');
      site.server.state.offline = true;
      const failed = page.waitForResponse(r => r.url().endsWith('/FindPreviews'));
      await page.evaluate(() => window.dispatchEvent(new Event('focus')));
      await (await failed).finished();
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      await expect(command).toHaveText('pnpm --filter website dev');
    });

    designTest(`${place} shows a refused start as a toast and lets the owner retry`, async ({ page, site }) => {
      const { server } = site;
      server.previews.clear();
      server.state.candidates = [{ name: 'Preview site', command: 'node serve.mjs', port: 4311, runnerId: machine.id, scriptDigest: 'e'.repeat(64) }];
      server.state.refusal = 'The preview command changed since it was shown.';
      await page.goto(`${site.origin}/#${base}/design/previews`);
      await expect(page.locator('.bw-none .mono')).toHaveText('node serve.mjs');
      const start = page.getByRole('button', { name: 'Start previews', ...exact });
      server.state.candidates[0]!.command = 'node new-site.mjs';
      await start.click();
      await expect(page.locator('.bw-none .mono')).toHaveText('node new-site.mjs');
      await expect(page.locator('.toasts')).toContainText(server.state.refusal);
      await expect(start).toBeEnabled();
      expect(server.previews.size).toBe(0);
      server.state.refusal = '';
      await start.click();
      await expect(page.getByText('Starting Preview site', exact)).toBeVisible();
      await expect(page.locator('button.bw-pick')).toHaveCount(0);
      server.setPreview(server.previews.get(key)![0]!.id, { state: PreviewState.FAILED, error: 'Cannot open port.' });
      await expect(page.getByText('Cannot open port.', exact)).toBeVisible();
    });

    for (const offline of [false, true]) {
      designTest(`${place} links to its preview settings when ${offline ? 'offline' : 'nothing was found'}`, async ({ page, site }) => {
        site.server.previews.clear();
        site.server.state.offline = offline;
        site.server.state.candidates = [];
        await page.goto(`${site.origin}/#${base}/design/previews`);
        await expect(page.getByText('No previews', exact)).toBeVisible();
        await expect(page.getByRole('button', { name: 'Start previews' })).toHaveCount(0);
        await page.getByRole('link', { name: 'Add preview', ...exact }).click();
        await expect(page).toHaveURL(`${site.origin}/#${base}/settings/previews`);
        await expect(page.getByRole('textbox', { name: 'Command of the new preview', ...exact })).toBeVisible();
        expect(site.server.callsOf('startFoundPreviews')).toEqual([]);
        await page.getByRole('textbox', { name: 'Name of the new preview', ...exact }).fill('Local');
        await page.getByRole('textbox', { name: 'Command of the new preview', ...exact }).fill('make preview');
        await page.getByRole('textbox', { name: 'Port of the new preview', ...exact }).fill('4010');
        await page.getByRole('button', { name: 'Add preview', ...exact }).click();
        await expect.poll(() => site.server.callsOf('savePreview')[0]?.body).toMatchObject({ ...target, command: 'make preview' });
      });
    }
  }
});

designTest('a site that is already running saves without a launch command', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/settings/previews`);
  await page.getByRole('textbox', { name: 'Name of the new preview', ...exact }).fill('Local site');
  const machines = page.getByRole('combobox', { name: 'Machine of the new preview', ...exact });
  await expect(machines.locator('option')).toHaveText([machine.name, other.name, sharing.name]);
  await machines.selectOption({ label: sharing.name });
  const choice = page.getByRole('checkbox', { name: 'Already running' });
  await expect(choice).toBeChecked();
  await expect(choice).toBeDisabled();
  await expect(page.getByRole('textbox', { name: 'Command of the new preview', ...exact })).toHaveCount(0);
  await page.getByRole('textbox', { name: 'Port of the new preview', ...exact }).fill('6007');
  await page.getByRole('button', { name: 'Add preview', ...exact }).click();
  await expect(toast(page)).toContainText('Added Local site');
  expect(site.server.callsOf('savePreview')[0]!.body).toMatchObject({ name: 'Local site', runnerId: sharing.id, useRunningSite: true, command: '', port: 6007 });
  await page.getByRole('row').filter({ has: page.getByRole('textbox', { name: 'Name of Local site', ...exact }) }).locator('a.bw-state').click();
  await expect(page.locator('.bw-none code')).toHaveText(/lgtm-runner share-preview pv-\d+-new 6007/);
  await page.getByRole('button', { name: 'Share site', ...exact }).click();
  await expect.poll(() => site.server.callsOf('startPreview').length).toBe(1);
  const error = 'This site has no local registration on the runner.';
  site.server.setPreview(String(site.server.callsOf('startPreview')[0]!.body.id), { state: PreviewState.FAILED, error });
  await expect(page.getByText(error, exact)).toBeVisible();
});

designTest('Settings → Previews adds, changes and removes previews with request keys, and refuses a duplicate name', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/settings/previews`);
  await expect(page.getByRole('textbox', { name: 'Name of Website', ...exact })).toHaveValue('Website');
  // A new preview with a name, a command, a port and a machine.
  await page.getByRole('textbox', { name: 'Name of the new preview', ...exact }).fill('Storybook');
  await page.getByRole('textbox', { name: 'Command of the new preview', ...exact }).fill('pnpm storybook');
  await page.getByRole('textbox', { name: 'Port of the new preview', ...exact }).fill('6006');
  await page.getByRole('combobox', { name: 'Machine of the new preview', ...exact }).selectOption({ label: other.name });
  await page.getByRole('button', { name: 'Add preview', ...exact }).click();
  await expect(toast(page)).toContainText('Added Storybook');
  const added = site.server.callsOf('savePreview')[0];
  keyed(added);
  expect(added!.body).toEqual({ id: '', projectId: project.id, repositoryId: '', name: 'Storybook', command: 'pnpm storybook', useRunningSite: false, port: 6006, runnerId: other.id });
  await expect(page.getByRole('textbox', { name: 'Name of Storybook', ...exact })).toHaveValue('Storybook');
  // A change of the command saves when the cursor leaves the field.
  const command = page.getByRole('textbox', { name: 'Command of Website', ...exact });
  await command.fill('pnpm dev --host');
  await command.press('Enter');
  await expect(toast(page)).toContainText('Preview saved');
  const changed = site.server.callsOf('savePreview')[1];
  keyed(changed);
  expect(changed!.body).toMatchObject({ id: 'pv-web', command: 'pnpm dev --host', port: 5173 });
  // A duplicate name is refused on its field, with the server's sentence.
  const name = page.getByRole('textbox', { name: 'Name of Docs', ...exact });
  await name.fill('Website');
  await name.press('Enter');
  await expect(page.getByRole('alert').filter({ hasText: 'The project already has a preview named Website.' })).toBeVisible();
  await expect(name).toHaveAttribute('aria-invalid', 'true');
  // A preview is removed after a confirm.
  await page.getByRole('button', { name: 'Remove Storybook', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Remove preview', ...exact }).click();
  await expect(page.getByRole('textbox', { name: 'Name of Storybook', ...exact })).toHaveCount(0);
  keyed(site.server.callsOf('removePreview')[0]);
  await expect(page.getByRole('textbox', { name: 'Name of Website', ...exact })).toBeVisible();
  await expect(page.getByRole('textbox', { name: 'Name of Docs', ...exact })).toBeVisible();
  // A preview's state opens it in Previews.
  await page.getByRole('link', { name: /Stopped/ }).first().click();
  await expect(page).toHaveURL(/\/design\/previews\?show=pv-web$/);
});

// Issue 1632: the watch sends one change at a time, so a watch that opens again must not add to the list it held.
designTest('a previews watch that opens again shows the previews as they are now', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/settings/previews`);
  await expect(page.getByRole('textbox', { name: 'Name of Website', ...exact })).toBeVisible();
  await expect(page.getByRole('textbox', { name: 'Name of Docs', ...exact })).toBeVisible();
  const opened = site.server.callsOf('watchPreviews').length;
  // While no watch is open, one preview is removed, one is added, and one changes.
  site.server.endPreviewWatches('p:' + project.id, (list, make) => [
    ...list.filter((p) => p.id !== 'pv-docs').map((p) => ({ ...p, command: 'pnpm dev --host' })),
    make('p:' + project.id, { id: 'pv-story', name: 'Storybook', command: 'pnpm storybook', port: 6006 }),
  ]);
  await expect(page.getByRole('textbox', { name: 'Name of Storybook', ...exact })).toBeVisible({ timeout: 15_000 });
  await expect(page.getByRole('textbox', { name: 'Name of Docs', ...exact })).toHaveCount(0);
  await expect(page.getByRole('textbox', { name: 'Command of Website', ...exact })).toHaveValue('pnpm dev --host');
  expect(site.server.callsOf('watchPreviews').length).toBeGreaterThan(opened);
  // The watch that opened again still takes one change at a time.
  site.server.setPreview('pv-story', { name: 'Stories' });
  await expect(page.getByRole('textbox', { name: 'Name of Stories', ...exact })).toBeVisible();
  await expect(page.getByRole('textbox', { name: 'Name of Website', ...exact })).toBeVisible();
});

designTest('the desktop uses a separate origin only while the display port is unreachable', async ({ page, site }) => {
  const local = 'http://product.localhost:41375/';
  const events: string[] = [];
  await page.exposeFunction('frameEvent', (event: string) => events.push(event));
  await page.addInitScript((url) => {
    if (window !== top) return;
    const report = (window as unknown as { frameEvent(event: string): Promise<void> }).frameEvent;
    window.studioFrames = {
      async open(path) { await report(path); return url; },
      async close(address) { await report(address); },
    };
  }, local);
  let reachable = false;
  await page.route(site.display.origin + '/**', route => reachable ? route.fallback() : route.abort('connectionrefused'));
  await page.route(local + '**', route => route.fulfill({ contentType: 'text/html', body: '<h1>Local product</h1>' }));
  site.server.setPreview('pv-web', { state: PreviewState.RUNNING, startedAt: timestampFromMs(Date.now()) });
  await page.goto(`${site.origin}/#${root}/design/previews?show=pv-web`);
  const frame = page.frameLocator('iframe.bw-frame');
  await expect(frame.getByText('Local product')).toBeVisible();
  await expect(page.getByText('The frame is unavailable.')).toHaveCount(0);
  expect(events).toEqual(['/frames/' + 'k'.repeat(52) + '/']);
  reachable = true;
  await page.getByRole('button', { name: 'Reload', ...exact }).click();
  await expect(frame.getByText('The script ran.')).toBeVisible();
  expect(events).toEqual(['/frames/' + 'k'.repeat(52) + '/', local]);
  await expect.poll(() => site.server.callsOf('releasePreview').at(-1)?.body.id).toBe('frame-1');
});

designTest('a preview whose display port is out of reach says so until Reload reaches it', async ({ page, site }) => {
  let reachable = false;
  await page.route(site.display.origin + '/**', (route) => reachable ? route.fallback() : route.abort('connectionrefused'));
  site.server.setPreview('pv-web', { state: PreviewState.RUNNING, startedAt: timestampFromMs(Date.now()) });
  await page.goto(`${site.origin}/#${root}/design/previews?show=pv-web`);
  const refusal = page.getByRole('alert').filter({ hasText: 'The frame is unavailable.' });
  await expect(refusal).toBeVisible();
  reachable = true;
  await page.getByRole('button', { name: 'Reload', ...exact }).click();
  await expect(page.frameLocator('iframe.bw-frame').getByRole('heading', { name: 'Product page', ...exact })).toBeVisible();
  await expect(refusal).toHaveCount(0);
});

designTest('Previews starts a preview, shows it in a frame with its scripts, reloads, and stops it', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/design/browser?show=pv-docs`);
  // A failed preview shows its error, and the bar names its machine and port.
  await expect(page.getByText('Docs errored while starting', exact)).toBeVisible();
  await expect(page.getByText('Error: listen EADDRINUSE 4000', exact)).toBeVisible();
  await expect(page.locator('.bw-where')).toHaveText(`${machine.name}:4000`);
  await expect(page.locator('.bw-where')).toHaveAttribute('title', `pnpm docs on ${machine.name}, in lgtm/preview-project`);
  // Start sends the request with a key, and the page shows the preview starting.
  await page.goto(`${site.origin}/#${root}/design/previews?show=pv-web`);
  await page.getByRole('button', { name: 'Run pnpm dev', ...exact }).click();
  await expect(page.getByText('Starting Website', exact)).toBeVisible();
  keyed(site.server.callsOf('startPreview')[0]);
  // A running preview shows in a frame. The frame is its own origin, so its cookie carries the script.
  site.server.setPreview('pv-web', { state: PreviewState.RUNNING, startedAt: timestampFromMs(Date.now()) });
  const frame = page.locator('iframe.bw-frame');
  await expect(frame).toHaveAttribute('sandbox', /allow-same-origin/);
  await expect(frame).toHaveAttribute('sandbox', /allow-scripts/);
  const inside = page.frameLocator('iframe.bw-frame');
  await expect(inside.getByRole('heading', { name: 'Product page', ...exact })).toBeVisible();
  await expect(inside.getByText('The script ran.', exact)).toBeVisible();
  const first = await frame.getAttribute('src');
  // A visible page renews its existing address even when the product has no socket.
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect.poll(() => site.server.callsOf('openPreview').at(-1)?.body.frameId).toMatch(/^frame-/);
  await expect(frame).toHaveAttribute('src', first!);
  expect(site.server.callsOf('releasePreview')).toEqual([]);
  // Reload opens a new address and gives the first one back.
  await page.getByRole('button', { name: 'Reload', ...exact }).click();
  await expect(frame).not.toHaveAttribute('src', first!);
  await expect.poll(() => site.server.callsOf('releasePreview').length).toBeGreaterThanOrEqual(1);
  // Stop sends the request with a key.
  await page.getByRole('button', { name: 'Stop', ...exact }).click();
  await expect(page.getByText('Website is not running', exact)).toBeVisible();
  keyed(site.server.callsOf('stopPreview')[0]);
});

designTest('Open in a new tab opens the bare page, renews it from a hidden window, and gives it back when it closes', async ({ page, site }) => {
  await page.clock.install();
  site.server.setPreview('pv-web', { state: PreviewState.RUNNING });
  await page.goto(`${site.origin}/#${root}/design/previews?show=pv-web`);
  const link = page.getByRole('button', { name: 'Open in a new tab', ...exact });
  const open = async () => {
    const popup = page.waitForEvent('popup');
    await link.click();
    const tab = await popup;
    await expect(tab.getByText('The script ran.', exact)).toBeVisible();
    return { tab, frame: 'frame-' + site.server.state.frames };
  };
  const { tab, frame } = await open();
  // The tab holds the site itself, at its full size, and the site cannot reach Studio.
  expect(new URL(tab.url()).origin).toBe(site.display.origin);
  expect(await tab.evaluate(() => [innerWidth, innerHeight, window.opener, document.referrer])).toEqual([page.viewportSize()!.width, page.viewportSize()!.height, null, '']);
  expect(site.server.callsOf('openPreview').at(-1)?.body).toEqual({ id: 'pv-web', frameId: '', ownTab: true, externalBrowser: false });
  tab.once('dialog', (dialog) => void dialog.accept());
  await tab.getByRole('button', { name: 'Delete', ...exact }).click();
  await expect(tab.getByRole('button', { name: 'true', ...exact })).toBeVisible();
  const download = tab.waitForEvent('download');
  await tab.getByRole('link', { name: 'Download', ...exact }).click();
  expect((await download).suggestedFilename()).toBe('file.txt');

  // Studio is hidden for longer than the lease, and its timers run once a minute.
  await page.evaluate(() => Object.defineProperty(document, 'visibilityState', { get: () => 'hidden' }));
  const renewals = () => site.server.callsOf('openPreview').filter((call) => call.body.frameId === frame).length;
  for (let minute = 0; minute < 25; minute++) {
    const before = renewals();
    site.display.lease.now += 60_000;
    await page.clock.fastForward(60_000);
    if (minute % 2) await expect.poll(renewals).toBeGreaterThan(before);
  }
  await tab.reload();
  await expect(tab.getByText('The script ran.', exact)).toBeVisible();
  // Leaving the Previews screen gives back its own frame and keeps the tab.
  await page.goto(`${site.origin}/#${root}/settings/previews`);
  const count = renewals();
  await page.clock.fastForward(120_000);
  await expect.poll(renewals).toBeGreaterThan(count);
  const released = () => site.server.callsOf('releasePreview').map((call) => call.body.id);
  expect(released()).not.toContain(frame);
  await tab.close();
  await page.clock.fastForward(60_000);
  await expect.poll(released).toContain(frame);
  const last = renewals();
  await page.clock.fastForward(300_000);
  await page.waitForTimeout(200);
  expect(renewals()).toBe(last);

  // A sign-in page that forbids frames and isolates itself opens, and leads back to the site.
  await page.goto(`${site.origin}/#${root}/design/previews?show=pv-web`);
  const { tab: signIn } = await open();
  await signIn.getByRole('link', { name: 'Sign in', ...exact }).click();
  await expect(signIn).toHaveTitle('Sign in');
  await page.clock.fastForward(60_000);
  await signIn.getByRole('link', { name: 'Continue', ...exact }).click();
  await expect(signIn.getByText('The script ran.', exact)).toBeVisible();
});

designTest('an open tab keeps the preview in use when a server restart loses its frame', async ({ page, site }) => {
  await page.clock.install();
  site.server.setPreview('pv-web', { state: PreviewState.RUNNING });
  await page.goto(`${site.origin}/#${root}/design/previews?show=pv-web`);
  const popup = page.waitForEvent('popup');
  await page.getByRole('button', { name: 'Open in a new tab', ...exact }).click();
  const tab = await popup;
  await expect(tab.getByText('The script ran.', exact)).toBeVisible();
  const url = tab.url();
  site.server.state.expired = 'frame-' + site.server.state.frames;
  await page.clock.fastForward(120_000);
  const starts = () => site.server.callsOf('openPreview').filter(call => call.body.ownTab);
  await expect.poll(() => starts().length).toBe(2);
  await expect(page.getByText('The preview tab lost its connection. Reopen it from Studio to reconnect.', exact)).toBeVisible();
  const replacement = 'frame-' + site.server.state.frames;
  expect(tab.url()).toBe(url);
  await page.clock.fastForward(120_000);
  await expect.poll(() => site.server.callsOf('openPreview').some(call => call.body.frameId === replacement)).toBe(true);
  await tab.close();
  await page.clock.fastForward(1_000);
  await expect.poll(() => site.server.callsOf('releasePreview').map(call => call.body.id)).toContain(replacement);
});

designTest('the desktop hands the bare page to the browser and renews one tab for each preview', async ({ page, site }) => {
  await page.clock.install();
  site.server.setPreview('pv-web', { state: PreviewState.RUNNING });
  await page.goto(`${site.origin}/#${root}/design/previews?show=pv-web`);
  const link = page.getByRole('button', { name: 'Open in a new tab', ...exact });
  await expect(link).toBeVisible();
  await page.evaluate(() => {
    const opened: string[] = [];
    Object.assign(window, { opened, studioDesktop: { site: 'server', command: async () => ({}), listen: () => () => {} },
      open: (url: string) => { opened.push(url); return null; } });
  });
  const opened = () => page.evaluate(() => (window as unknown as { opened: string[] }).opened);
  const tabs = () => site.server.callsOf('openPreview').filter((call) => call.body.ownTab).length;
  await link.click();
  await expect.poll(async () => (await opened()).length).toBe(1);
  expect(new URL((await opened())[0]!).origin).toBe(site.display.origin);
  expect(tabs()).toBe(1);
  expect(site.server.callsOf('openPreview').find(call => call.body.ownTab)?.body.externalBrowser).toBe(true);
  const first = 'frame-' + site.server.state.frames;
  await page.clock.fastForward(130_000);
  await expect.poll(() => site.server.callsOf('openPreview').filter((call) => call.body.frameId === first).length).toBe(1);
  await link.click();
  await expect.poll(() => site.server.callsOf('releasePreview').map((call) => call.body.id)).toContain(first);
});

designTest('the first Start after Stop uses a fresh key when the earlier Start reply was lost', async ({ page, site }) => {
  await page.route(`**/${PreviewService.typeName}/StartPreview`, async (route) => {
    const response = await route.fetch();
    expect(response.ok()).toBe(true);
    await route.abort('connectionfailed');
  }, { times: 1 });
  await page.goto(`${site.origin}/#${root}/design/previews?show=pv-web`);
  const run = page.getByRole('button', { name: 'Run pnpm dev', ...exact });
  await run.click();
  await expect(page.getByText('Starting Website', exact)).toBeVisible();
  await expect(toast(page).locator('.toast.error')).toBeVisible();
  const first = site.server.callsOf('startPreview')[0];
  keyed(first);

  site.server.setPreview('pv-web', { state: PreviewState.RUNNING });
  await page.getByRole('button', { name: 'Stop', ...exact }).click();
  await expect(run).toBeVisible();
  await run.click();
  await expect(page.getByText('Starting Website', exact)).toBeVisible();
  const starts = site.server.callsOf('startPreview');
  expect(starts).toHaveLength(2);
  keyed(starts[1]);
  expect(starts[1]!.key).not.toBe(first!.key);
});

designTest('Architecture opens for a project and for a repository with one watch call, and opens no frame and starts no job or turn', async ({ page, site }) => {
  for (const base of [root, '/r/' + repository.id]) {
    const before = { watches: site.server.callsOf('watchArchitecture').length, calls: site.sent('ArchitectureService').length };
    await page.goto(site.origin + '/#' + base + '/design/architecture');
    await expect(designRow(page).getByRole('link', { name: 'Architecture', ...exact })).toHaveAttribute('aria-current', 'page');
    // A repository without a graph shows the start panel. The project shows the Architecture of its repository.
    await expect(startPanel(page)).toBeVisible();
    await expect(page.locator('section.arch')).toHaveAttribute('data-phase', 'start');
    await expect(startPanel(page).getByRole('button', { name: /^Start/ })).toBeDisabled();
    await page.waitForTimeout(400);
    const watches = site.server.callsOf('watchArchitecture').slice(before.watches);
    expect(watches.map((call) => call.body)).toEqual([{ id: repository.id }]);
    expect(site.sent('ArchitectureService').slice(before.calls)).toEqual(['WatchArchitecture']);
    await expect(page.locator('.arch iframe')).toHaveCount(0);
  }
  // No preview frame was opened for the tab, and no message went to an agent.
  expect(site.server.callsOf('openPreview')).toEqual([]);
  expect(site.sent('AgentService').filter((method) => !method.startsWith('Watch'))).toEqual([]);
});

designTest('desktop projects and repositories put Browser last and retain older preview links', async ({ page, site }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, 'studioBrowser', { value: {
      listen() { return () => {}; },
      command(name: string) { if (name === 'close') document.documentElement.dataset.closed = 'yes'; },
    } });
  });
  for (const [base, name, id] of [[root, 'Website', 'pv-web'], ['/r/' + repository.id, 'Main site', 'pv-main']] as const) {
    await page.goto(site.origin + '/#' + base + '/design');
    const row = designRow(page);
    const browser = row.getByRole('link', { name: 'Browser', ...exact });
    const previews = row.getByRole('link', { name: 'Previews', ...exact });
    const address = page.getByRole('textbox', { name: 'Website address' });
    await expect(row.getByRole('link')).toHaveText(['Previews', 'Architecture', 'Browser']);
    await expect(previews).toHaveAttribute('aria-current', 'page');
    await browser.click();
    await expect(browser).toHaveAttribute('aria-current', 'page');
    await expect(address).toBeVisible();
    await expect(page.getByRole('button', { name: /^(Address|Project previews)$/ })).toHaveCount(0);
    await expect(previews).toHaveAttribute('href', '#' + base + '/design/previews');
    await previews.click();
    await expect(page.locator('html')).toHaveAttribute('data-closed', 'yes');
    await expect(previews).toHaveAttribute('aria-current', 'page');
    await expect(page.locator('.bw-pick')).toContainText(name);
    await expect(address).toHaveCount(0);
    await browser.click();
    await expect(address).toBeVisible();
    await page.goto(site.origin + '/#' + base + '/design/browser?show=' + id);
    await expect(previews).toHaveAttribute('aria-current', 'page');
    await expect(page.locator('.bw-pick')).toContainText(name);
  }
});

designTest('desktop sites work without a preview service and yield to Studio dialogs', async ({ page, site }) => {
  await page.addInitScript(() => {
    let receive = (_s: unknown) => {};
    const events = document.documentElement;
    Object.defineProperty(window, 'studioBrowser', { value: {
      listen(fn: typeof receive) { receive = fn; return () => { receive = () => {}; }; },
      command(name: string, value: unknown) {
        const el = events || document.documentElement;
        if (name === 'bounds') el.dataset.guest = value ? 'shown' : 'hidden';
        if (name === 'close') el.dataset.closed = 'yes';
        if (name === 'open') {
          el.dataset.url = String(value);
          receive({ url: 'http://localhost:5173/', back: false, forward: false, loading: false, error: '' });
        }
      },
    } });
  });
  site.server.state.offered = false;
  await page.goto(site.origin + '/#' + root + '/design/browser');
  const url = page.getByRole('textbox', { name: 'Website address' });
  await expect(designRow(page).getByRole('link')).toHaveText(['Browser']);
  await url.fill('localhost:5173');
  await url.press('Enter');
  const html = page.locator('html');
  await expect(html).toHaveAttribute('data-url', 'localhost:5173');
  await expect(url).toHaveValue('http://localhost:5173/');
  for (const width of [1440, 1024, 390, 320]) {
    await page.setViewportSize({ width, height: 810 });
    await expect(html).toHaveAttribute('data-guest', 'shown');
    await expect.poll(() => page.locator('.bw-bar').evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThan(2);
    await expect.poll(() => page.locator('.bw-host').evaluate(el => el.clientHeight)).toBeGreaterThan(120);
  }
  await page.evaluate(() => {
    const dialog = document.createElement('dialog');
    dialog.textContent = 'Overlay';
    document.body.append(dialog);
    dialog.showModal();
  });
  await expect(html).toHaveAttribute('data-guest', 'hidden');
  await page.evaluate(() => document.querySelector('dialog')?.remove());
  await expect(html).toHaveAttribute('data-guest', 'shown');
  await page.goto(site.origin + '/#' + root + '/settings');
  await expect(html).toHaveAttribute('data-closed', 'yes');
});

designTest('new previews keep an editable command beside narrow project layouts', async ({ page, site }) => {
  await page.goto(site.origin + '/#' + root + '/settings/previews');
  const editor = page.locator('.pv-table tbody tr').last();
  for (const width of [1024, 768, 390, 320]) {
    await page.setViewportSize({ width, height: 800 });
    await expect.poll(() => editor.locator('input').nth(1).evaluate(el => el.clientWidth)).toBeGreaterThan(120);
    await expect.poll(() => editor.evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThan(2);
  }
});

designTest('desktop tabs preserve size choices and Inspect sends real page dimensions while fitting the pane', async ({ page, site }) => {
  await page.addInitScript(() => {
    let receive = (_value: unknown) => {};
    let active = 1, inspecting = false, picking = false;
    let tabs = [{ id: 1, title: 'First site' }];
    Object.defineProperty(window, 'studioBrowser', { value: {
      listen(fn: typeof receive) { receive = fn; return () => {}; },
      command(name: string, value: number | Record<string, number>) {
        if (name === 'bounds') {
          document.documentElement.dataset.viewport = JSON.stringify(value || null);
          return;
        }
        if (name === 'inspect') inspecting = !inspecting;
        if (name === 'pick') picking = !picking;
        if (name === 'new') { tabs.push({ id: 2, title: 'Second site' }); active = 2; inspecting = false; }
        if (name === 'select') active = Number(value);
        if (name === 'remove') tabs = tabs.filter(tab => tab.id !== value);
        receive({ tabs: [...tabs], active, inspecting, picking, url: 'http://localhost:5173/' + active, error: '' });
      },
    } });
  });
  site.server.state.offered = false;
  await page.goto(site.origin + '/#' + root + '/design/browser');
  const button = (name: string) => page.getByRole('button', { name, exact: true });
  const width = page.getByRole('spinbutton', { name: 'Viewport width' });
  const height = page.getByRole('spinbutton', { name: 'Viewport height' });
  await button('Inspect').click();
  await width.fill('1410');
  await width.press('Enter');
  await height.fill('933');
  await height.press('Enter');
  const measure = () => page.locator('html').evaluate(el => JSON.parse(el.dataset.viewport || 'null'));
  await expect.poll(measure).toMatchObject({ viewportWidth: 1410, viewportHeight: 933 });
  expect((await measure()).width).toBeLessThan(1410);
  await button('Swap width and height').click();
  await expect(width).toHaveValue('933');
  await button('Fit pane').click();
  const before = Number(await width.inputValue());
  const grip = (await button('Resize viewport').boundingBox())!;
  await expect(button('Resize viewport')).toBeInViewport();
  await page.mouse.move(grip.x + 4, grip.y + 4);
  await page.mouse.down();
  await page.mouse.move(grip.x - 46, grip.y - 46, { steps: 5 });
  await page.mouse.up();
  await expect(width).toHaveValue(String(before - 100));
  await button('New tab').click();
  await expect(page.getByRole('textbox', { name: 'Website address' })).toHaveValue('http://localhost:5173/2');
  await button('First site').click();
  await button('Close tab Second site').click();
  await expect(button('Second site')).toHaveCount(0);
  await button('Inspect').click();
  await expect(width).toHaveValue(String(before - 100));
  await button('Pick an element').click();
  await expect(page.locator('.bw-origin')).toContainText('Click to copy');
  for (const w of [1024, 390, 320]) {
    await page.setViewportSize({ width: w, height: 840 });
    await expect.poll(measure).toMatchObject({ viewportWidth: before - 100 });
    await expect.poll(() => page.locator('.bw-native').evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThan(2);
  }
});
