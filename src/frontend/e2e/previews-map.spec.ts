// Previews and the architecture map on a server (item s2-rest-G-W of docs/specs/2026-12-02-rest-of-the-website-design.md).
//
// The website is the real build. A fixture server answers the watches that a project and a repository need, and
// PreviewService and MapService from records in memory. A second loopback server stands in for a display port: it
// serves a frame's page when the request carries the frame's key, sets a cookie, and serves the page's script only
// with that cookie. The paired checks G1 to G4 run the real server and client; these checks cover the website's half.
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';
import type { AddressInfo } from 'node:net';
import { equals } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { ClientService, ClientState } from '@lgtm/api/clients';
import { MapService, MapState } from '@lgtm/api/map';
import { PreviewSchema, PreviewService, PreviewState, type Preview } from '@lgtm/api/preview';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const machine = { id: 'pm-machine', name: 'Preview machine', state: ClientState.ONLINE, agentLimit: 4 };
const other = { id: 'pm-other', name: 'Second machine', state: ClientState.ONLINE, agentLimit: 4 };
const folder = { id: 'pm-folder', clientId: machine.id, resolvedPath: '/fixture/pm' };
const repository = { id: 'pm-repo', name: 'Preview repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'pm-project', name: 'Preview project', leadAgentId: 'pm-lead', repositoryId: repository.id, folderId: folder.id, clientId: machine.id };
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, clientId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.IDLE, threadRevision: 1n };
const root = `/p/${project.id}`;

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

interface Call { method: string; key: string | null; body: Record<string, unknown> }
interface MapRecord { state: MapState; building: boolean; modifiedAt: number; generatedAt: number }

// The stand-in of a display port. The key passes once and sets a cookie; the script needs the cookie.
async function displayPort() {
  const keys = new Set<string>();
  const seen: { path: string; cookie: string }[] = [];
  const server = createServer((request: IncomingMessage, response: ServerResponse) => {
    const url = new URL(request.url ?? '/', 'http://127.0.0.1');
    const cookie = request.headers.cookie ?? '';
    seen.push({ path: url.pathname, cookie });
    const key = url.searchParams.get('lgtm_frame');
    const passed = key && keys.has(key) ? key : /lgtm_pass=(\w+)/.exec(cookie)?.[1];
    if (!passed || !keys.has(passed)) { response.writeHead(404).end(); return; }
    if (key) response.setHeader('Set-Cookie', `lgtm_pass=${key}; Path=/; HttpOnly; SameSite=Lax`);
    if (url.pathname === '/app.js') {
      response.writeHead(200, { 'Content-Type': 'text/javascript' }).end("document.getElementById('said').textContent = 'The script ran.';");
    } else if (url.pathname === '/map') {
      response.writeHead(200, { 'Content-Type': 'text/html' }).end('<!doctype html><title>Map</title><h1>Codebase map page</h1>');
    } else {
      response.writeHead(200, { 'Content-Type': 'text/html' }).end('<!doctype html><title>Product</title><h1>Product page</h1><p id="said"></p><script src="/app.js"></script>');
    }
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));
  const origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  return {
    origin, keys, seen,
    stop: () => new Promise<void>((done) => { server.closeAllConnections(); server.close(() => done()); }),
  };
}

type Display = Awaited<ReturnType<typeof displayPort>>;

function fixture(display: Display) {
  const calls: Call[] = [];
  const state = { offered: true, frames: 0 };
  const previews = new Map<string, Preview[]>();
  const startReceipts = new Set<string>();
  const maps = new Map<string, MapRecord>();
  const listeners = new Set<() => void>();
  const changed = () => { for (const l of listeners) l(); };
  const openWatches = new Set<AbortController>();
  const placeOf = (r: { projectId: string; repositoryId: string }) => r.repositoryId ? 'r:' + r.repositoryId : 'p:' + r.projectId;
  const preview = (place: string, p: Partial<Preview> & { id: string; name: string }) => ({
    projectId: place.startsWith('p:') ? place.slice(2) : '', repositoryId: place.startsWith('r:') ? place.slice(2) : '',
    command: 'pnpm dev', port: 5173, clientId: machine.id, clientName: machine.name, branch: place.startsWith('r:') ? 'main' : 'lgtm/preview-project',
    state: PreviewState.STOPPED, error: '', ...p,
  }) as Preview;
  previews.set('p:' + project.id, [
    preview('p:' + project.id, { id: 'pv-web', name: 'Website' }),
    preview('p:' + project.id, { id: 'pv-docs', name: 'Docs', command: 'pnpm docs', port: 4000, state: PreviewState.FAILED, error: 'Error: listen EADDRINUSE 4000' }),
  ]);
  previews.set('r:' + repository.id, [preview('r:' + repository.id, { id: 'pv-main', name: 'Main site', command: 'make serve', port: 8000 })]);
  maps.set('p:' + project.id, { state: MapState.NONE, building: false, modifiedAt: 0, generatedAt: 0 });
  maps.set('r:' + repository.id, { state: MapState.READY, building: false, modifiedAt: Date.now() - 3 * 3600_000, generatedAt: Date.now() - 3 * 3600_000 });
  const find = (id: string) => [...previews.values()].flat().find((p) => p.id === id);
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    const key = context.requestHeader.get('Lgtm-Request-Key');
    calls.push({ method, key, body });
    return key;
  };
  const frame = (path: string) => {
    const key = `key${++state.frames}`;
    display.keys.add(key);
    return { id: `frame-${state.frames}`, url: `${display.origin}${path}?lgtm_frame=${key}`, expiresAt: timestampFromMs(Date.now() + 600_000) };
  };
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
      product: 'lgtm-studio', contract: 1, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, ...(state.offered ? [PreviewService.typeName, MapService.typeName] : [])],
    }));
    router.rpc(ClientService.method.watchClients, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { clients: [machine, other] } } };
      await untilAborted(signal);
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
            for (const p of current) {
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
      savePreview: (request, context) => {
        record('savePreview', context, { id: request.id, projectId: request.projectId, repositoryId: request.repositoryId, name: request.name, command: request.command, port: request.port, clientId: request.clientId });
        const place = placeOf(request);
        const list = previews.get(place) ?? [];
        if (list.some((p) => p.name === request.name && p.id !== request.id)) throw new ConnectError(`The project already has a preview named ${request.name}.`, Code.AlreadyExists);
        const client = [machine, other].find((m) => m.id === request.clientId) ?? machine;
        const saved = request.id
          ? Object.assign(list.find((p) => p.id === request.id)!, { name: request.name, command: request.command, port: request.port, clientId: client.id, clientName: client.name })
          : preview(place, { id: `pv-${list.length + 1}-new`, name: request.name, command: request.command, port: request.port, clientId: client.id, clientName: client.name });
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
        record('openPreview', context, { id: request.id });
        return { frame: frame('/') };
      },
      releasePreview: (request, context) => { record('releasePreview', context, { id: request.id }); return {}; },
    });

    router.service(MapService, {
      watchMap: (request, { signal }) => {
        record('watchMap', { requestHeader: new Headers() } as HandlerContext, { projectId: request.projectId, repositoryId: request.repositoryId });
        return watch(signal, () => {
          const m = maps.get(placeOf(request))!;
          return {
            map: {
              projectId: request.projectId, repositoryId: request.repositoryId, state: m.state, building: m.building, sizeBytes: 2048n,
              ...(m.modifiedAt && { modifiedAt: timestampFromMs(m.modifiedAt), facts: { generatedAt: timestampFromMs(m.generatedAt), files: 120, lines: 8400, parts: 9, links: 210 } }),
            },
          };
        });
      },
      buildMap: (request, context) => {
        record('buildMap', context, { projectId: request.projectId, repositoryId: request.repositoryId });
        maps.get(placeOf(request))!.building = true;
        changed();
        return {};
      },
      openMap: (request, context) => {
        record('openMap', context, { projectId: request.projectId, repositoryId: request.repositoryId });
        return { frame: frame('/map') };
      },
      releaseMap: (request, context) => { record('releaseMap', context, { id: request.id }); return {}; },
    });
  }
  return {
    routes, calls, state, previews, maps,
    callsOf: (method: string) => calls.filter((c) => c.method === method),
    setPreview(id: string, change: Partial<Preview>) { Object.assign(find(id)!, change); changed(); },
    /** Ends every open previews watch, and changes the previews of a place while no watch is open. */
    endPreviewWatches(place: string, next: (list: Preview[], make: typeof preview) => Preview[]) {
      for (const ended of openWatches) ended.abort();
      openWatches.clear();
      previews.set(place, next(previews.get(place) ?? [], preview));
    },
    setMap(place: string, change: Partial<MapRecord>) { Object.assign(maps.get(place)!, change); changed(); },
  };
}

type Fixture = ReturnType<typeof fixture>;
const designTest = test.extend<{ site: { origin: string; server: Fixture; display: Display } }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const display = await displayPort();
    try {
      const server = fixture(display);
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: server.routes });
      try {
        const allowed = new Set([web.origin, peer.origin, display.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ origin: web.origin, server, display });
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
const keyed = (call: Call | undefined) => expect(call?.key, `${call?.method} carries a request key.`).toMatch(/^[0-9a-f]{32}$/);

designTest('the website Design view shows Previews and Architecture when the server offers them, and says not connected otherwise', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/design`);
  // The row holds only the pages that the server answers, and the first of them opens.
  await expect(designRow(page).getByRole('link')).toHaveText(['Previews', 'Architecture']);
  await expect(designRow(page).getByRole('link', { name: 'Previews', ...exact })).toHaveAttribute('aria-current', 'page');
  await expect(page.locator('.bw-pick')).toContainText('Website');
  await designRow(page).getByRole('link', { name: 'Architecture', ...exact }).click();
  await expect(page.getByRole('button', { name: 'Draw the architecture', ...exact })).toBeVisible();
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
  expect(added!.body).toEqual({ id: '', projectId: project.id, repositoryId: '', name: 'Storybook', command: 'pnpm storybook', port: 6006, clientId: other.id });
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

designTest('Previews starts a preview, shows it in a frame with its scripts, reloads, opens a new tab, and stops it', async ({ page, site }) => {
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
  // Reload opens a new address and gives the first one back.
  await page.getByRole('button', { name: 'Reload', ...exact }).click();
  await expect(frame).not.toHaveAttribute('src', first!);
  await expect.poll(() => site.server.callsOf('releasePreview').length).toBeGreaterThanOrEqual(1);
  // The new tab opens the frame's address.
  const second = await frame.getAttribute('src');
  await expect(page.getByRole('link', { name: 'Open in a new tab', ...exact })).toHaveAttribute('href', second!);
  // Stop sends the request with a key.
  await page.getByRole('button', { name: 'Stop', ...exact }).click();
  await expect(page.getByText('Website is not running', exact)).toBeVisible();
  keyed(site.server.callsOf('stopPreview')[0]);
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

designTest('Architecture asks for the map, shows it being built, and then shows it in a frame', async ({ page, site }) => {
  await page.goto(`${site.origin}/#${root}/design/architecture`);
  await page.getByRole('button', { name: 'Draw the architecture', ...exact }).click();
  await expect(page.getByText('An agent is reading the code', exact)).toBeVisible();
  const build = site.server.callsOf('buildMap')[0];
  keyed(build);
  expect(build!.body).toEqual({ projectId: project.id, repositoryId: '' });
  // The turn ends with a map.
  const built = Date.now() - 5 * 60_000;
  site.server.setMap('p:' + project.id, { state: MapState.READY, building: false, modifiedAt: built, generatedAt: built });
  const frame = page.locator('iframe.map-frame');
  await expect(frame).toHaveAttribute('sandbox', 'allow-scripts allow-popups');
  await expect(page.frameLocator('iframe.map-frame').getByRole('heading', { name: 'Codebase map page', ...exact })).toBeVisible();
  // The bar says when the map was built, and its counts are on the line's tip.
  await expect(page.locator('.map-facts')).toHaveText(/^Built [45] min ago$/);
  await expect(page.locator('.map-facts')).toHaveAttribute('data-tip', '120 files, 8,400 lines');
  // Update asks again, and the button shows the map being built.
  await page.getByRole('button', { name: 'Update', ...exact }).click();
  await expect(page.getByRole('button', { name: 'Updating', ...exact })).toBeDisabled();
  keyed(site.server.callsOf('buildMap')[1]);
});

designTest('a repository\'s Design view shows the previews and the map of its main checkout', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/r/${repository.id}/design`);
  await expect(designRow(page).getByRole('link')).toHaveText(['Previews', 'Architecture']);
  await expect(page.locator('.bw-pick')).toContainText('Main site');
  expect(site.server.callsOf('watchPreviews').at(-1)!.body).toEqual({ projectId: '', repositoryId: repository.id });
  await expect(page.locator('.bw-where')).toHaveAttribute('title', `make serve on ${machine.name}, in main`);
  await designRow(page).getByRole('link', { name: 'Architecture', ...exact }).click();
  await expect(page.frameLocator('iframe.map-frame').getByRole('heading', { name: 'Codebase map page', ...exact })).toBeVisible();
  expect(site.server.callsOf('openMap').at(-1)!.body).toEqual({ projectId: '', repositoryId: repository.id });
  await expect(page.locator('.map-facts')).toHaveText(/^Built (2 hr 59 min|3 hr) ago$/);
});

designTest('desktop projects and repositories put Previews beside Browser and retain older preview links', async ({ page, site }) => {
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
    await expect(row.getByRole('link')).toHaveText(['Browser', 'Previews', 'Architecture']);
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
