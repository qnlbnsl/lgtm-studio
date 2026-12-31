import { randomUUID } from 'node:crypto';
import { join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { expect, type Page } from '@playwright/test';
import { Code, ConnectError, type ConnectRouter } from '@connectrpc/connect';
import { DesignRoomService } from '@lgtm/api/design_room';
import { MockupService } from '@lgtm/api/mockups';
import { StreamService } from '@lgtm/api/streams';
import { AgentService } from '@lgtm/api/agents';
import { ProjectService } from '@lgtm/api/projects';
import { RunnerService } from '@lgtm/api/runners';
import { roomBytes, roomDecoder } from '../src/server/design-room';
import { serveAgentServer } from './support/agent-server';
import { project, registerHandoverWorkspace, repositoryRoot, untilAborted } from './support/final-gaps-pages';
import { sharedStreams } from './support/shared-streams';
import { serveWebsite, test } from './support/repository-server';

// Set LGTM_EDITOR_DIST to the image's /srv/editor and LGTM_ROOM_FIXTURE to
// deploy/editor/tests/room.mjs copied into the built OpenPencil workspace.
const dist = process.env.LGTM_EDITOR_DIST;
const fixture = process.env.LGTM_ROOM_FIXTURE;
test.skip(!dist || !fixture, 'Requires the built editor and its offline room fixture.');
test.use({ colorScheme: 'dark', ignoreHTTPSErrors: true });

test('two editors keep local undo and selection when one rejoins a shared drawing', async ({ page, context, website }) => {
  test.setTimeout(120_000);
  const { drawing } = await import(pathToFileURL(fixture!).href);
  const rooms = [drawing({ roomBytes, roomDecoder })];
  const layer = rooms[0].id;
  const checkout = Buffer.from(await rooms[0].file());
  const clients = new Map<string, { send(bytes: Uint8Array): void; drop(): void }>();
  const firstJoin = Promise.withResolvers<void>();
  let paused = false;
  let denied = false;
  let delayVector = false;
  let releaseVector: () => void;
  let readOnly = false;
  const display = 'https://editor.test';
  const file = display + '/files/Storefront.fig?lgtm_frame=test';
  let fileCopy: string | undefined;
  let fileReads = 0;
  const web = await serveWebsite(website);
  function routes(router: ConnectRouter) {
    registerHandoverWorkspace(router, [MockupService.typeName, DesignRoomService.typeName, StreamService.typeName]);
    router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { projects: [project] } } };
      await untilAborted(signal);
    });
    router.rpc(MockupService.method.watchDesignFile, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { files: [{ exists: true, path: 'Storefront.fig' }] } } };
      await untilAborted(signal);
    });
    router.rpc(MockupService.method.openDesignEditor, () => ({ frame: { id: randomUUID(), url: display + '/?lgtm_frame=test&file=' + encodeURIComponent(file) } }));
    router.rpc(MockupService.method.releaseMockFrame, () => ({}));
    router.rpc(DesignRoomService.method.openDesignRoom, async function* (_, { signal }) {
      await firstJoin.promise;
      if (denied) throw new ConnectError('Access ended', Code.PermissionDenied);
      if (fileCopy) throw new ConnectError('Too large', Code.OutOfRange);
      if (paused) throw new ConnectError('Restarting', Code.Unimplemented);
      const id = randomUUID();
      const queue: Uint8Array[] = [];
      let wake = () => {};
      let dropped = false;
      const deliver = (bytes: Uint8Array) => {
        for (let i = 0; i < bytes.length; i += 32768) queue.push(bytes.subarray(i, i + 32768));
        wake();
      };
      const member = rooms.at(-1).open(id, (bytes: Uint8Array) => {
        const kind = delayVector && roomDecoder()(bytes).next().value?.case;
        if (kind === 'stateVector') {
          releaseVector = () => { delayVector = false; deliver(bytes); };
          return;
        }
        deliver(bytes);
        // An ordered status frame proves the editor processed the early acceptance.
        if (kind === 'accepted') deliver(roomBytes({ case: 'saveFailed', value: {} }));
      }, readOnly);
      clients.set(id, { send: member.receive, drop() { dropped = true; wake(); } });
      signal.addEventListener('abort', () => wake(), { once: true });
      try {
        yield { change: { case: 'joinId', value: id } };
        while (!signal.aborted && !dropped) {
          if (!queue.length) await new Promise<void>(resolve => { wake = resolve; });
          const data = queue.shift();
          if (data) yield { change: { case: 'data', value: data } };
        }
      } finally { clients.delete(id); member.close(); }
    });
    router.rpc(DesignRoomService.method.sendDesignRoom, ({ joinId, data }) => {
      const client = clients.get(joinId);
      if (!client) throw new ConnectError('Ended', Code.NotFound);
      client.send(data);
      return {};
    });
  }
  const shared = sharedStreams(routes, [DesignRoomService, AgentService, ProjectService, MockupService, RunnerService]);
  const server = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
    routes(router);
    shared.register(router);
  } });
  async function open(p: Page) {
    await p.addInitScript(() => {
      addEventListener('message', event => {
        if (event.data?.type === 'lgtm-design-dirty') document.body.dataset.dirty = String(event.data.dirty);
      });
    });
    await p.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
    await p.route(display + '/**', route => {
      if (route.request().url() === file) {
        fileReads++;
        if (!fileCopy) return route.fulfill({ body: checkout, headers: { 'Lgtm-Design-File': '1' } });
        return route.fulfill({ path: fileCopy, headers: { 'Lgtm-Design-File': '1' } });
      }
      const path = new URL(route.request().url()).pathname;
      return route.fulfill({ path: join(dist!, path === '/' ? 'index.html' : path) });
    });
    await p.goto(web.origin + '/#' + repositoryRoot + '/design');
    if (p === page) await p.getByRole('button', { name: 'Hide the conversation with the repository agent' }).click();
    const frame = p.frameLocator('iframe[title="OpenPencil"]');
    const status = frame.locator('[data-test-id="collab-room-status"]');
    if (p === page) {
      await expect(frame.getByText('Subtotal', { exact: true }).first()).toBeVisible({ timeout: 30_000 });
      await expect(status).toHaveText('Joining…');
      expect(await frame.locator('body').evaluate(() =>
        (window as any).openPencil.getStore().state.hostRestrictions.readOnly)).toBe(true);
      firstJoin.resolve();
    }
    if (fileCopy) await expect(frame.getByText('Subtotal', { exact: true }).first()).toBeVisible({ timeout: 30_000 });
    else await expect(status).toHaveText('Live', { timeout: 30_000 });
    const body = frame.locator('body');
    return {
      frame, status,
      change: (props: object, id = layer) => body.evaluate((_, { layer, props }) => {
        const editor = (window as any).openPencil.getStore();
        editor.select([layer]);
        editor.recordEdit({ label: 'Resize' }, () => editor.graph.updateNode(layer, props));
      }, { layer: id, props }),
      state: (nodeId = layer) => body.evaluate((_, id) => {
        const editor = (window as any).openPencil.getStore();
        const node = editor.graph.getNode(id);
        return { width: node?.width, height: node?.height, selected: editor.state.selectedIds.has(id),
          dirty: editor.hasUnsavedChanges(), zoom: editor.state.zoom, x: editor.state.panX, y: editor.state.panY };
      }, nodeId),
      undo: () => body.evaluate(() => (window as any).openPencil.getStore().undo.undo()),
    };
  }
  try {
    const a = await open(page);
    await expect(a.frame.getByText('Subtotal', { exact: true }).first()).toBeVisible();
    await a.frame.locator('[data-test-id="collab-everyone"]').click();
    const people = a.frame.locator('[data-test-id="collab-presence-list"]');
    for (const name of ['You', 'Layout', 'Checkout', 'Subtotal', 'Pay now']) await expect(people).toContainText(name);
    await expect(a.frame.locator('[data-test-id="collab-share-button"]')).toHaveCount(0);
    if (process.env.LGTM_PRESENCE) {
      await page.locator('iframe[title="OpenPencil"]').screenshot({ path: process.env.LGTM_PRESENCE });
    }
    await page.keyboard.press('Escape');
    const copy = page.waitForEvent('download');
    await a.frame.locator('body').evaluate(() => (window as any).openPencil.getStore().saveFigFileAs());
    expect((await copy).suggestedFilename()).toBe('Storefront.fig');
    const second = await context.newPage();
    // A second member starts from the original file. The live width wins.
    await a.change({ width: 357 });
    await expect.poll(a.state).toMatchObject({ width: 357, dirty: false });
    const b = await open(second);
    await expect.poll(b.state).toMatchObject({ width: 357, dirty: false });
    await a.undo();
    await expect.poll(b.state).toMatchObject({ width: 320 });
    expect(shared.started.some(path => path.endsWith('/OpenDesignRoom'))).toBe(true);
    for (const colorScheme of ['dark', 'light'] as const) {
      const third = await context.newPage();
      await third.addInitScript(theme => localStorage.setItem('open-pencil:theme', theme), colorScheme);
      const revoked = await open(third);
      paused = true;
      Array.from(clients.values()).at(-1)!.drop();
      await expect(revoked.status).toHaveText('Reconnecting…');
      await revoked.change({ width: 369 });
      await expect.poll(revoked.state).toMatchObject({ width: 369, dirty: true });
      denied = true;
      await expect(revoked.status).toHaveText('Drawing closed');
      await expect(revoked.frame.getByText('Download copy')).toBeVisible();
      expect(await revoked.frame.locator('body').evaluate(() =>
        (window as any).openPencil.getStore().state.hostRestrictions.readOnly)).toBe(true);
      // Use the real pending-copy controls. Vary the text independently of
      // the network so even short-lived statuses get a layout check.
      const pane = third.locator('iframe[title="OpenPencil"]');
      await expect(revoked.frame.locator('html')).toHaveAttribute('data-theme', colorScheme);
      for (const width of [680, 400]) {
        await pane.evaluate((el, w) => el.style.width = w + 'px', width);
        await expect(revoked.frame.locator('[data-test-id="mobile-presence"]')).toBeVisible();
        const failures = await revoked.status.evaluate(el => {
          const copy = el.nextElementSibling!;
          const text = el.lastChild!;
          const original = text.nodeValue;
          const names = ['Live', 'Joining…', 'Read-only', 'Reconnecting…', 'The file was replaced.',
            'Drawing closed', 'Edits were refused.', 'File save failed.'];
          const failed = names.filter(name => {
            text.nodeValue = name;
            if (el.textContent?.trim() !== name) return true;
            return [el, copy].some(control => {
              const box = control.getBoundingClientRect();
              const style = getComputedStyle(control);
              return style.backgroundColor === 'rgba(0, 0, 0, 0)' || style.backgroundColor === style.color ||
                box.left < 0 || box.right > innerWidth || control.scrollWidth > control.clientWidth ||
                document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2) !== control;
            });
          });
          text.nodeValue = original;
          return failed;
        });
        expect(failures, colorScheme + ' at ' + width).toEqual([]);
        if (process.env.LGTM_PRESENCE_DIR) await pane.screenshot({
          path: process.env.LGTM_PRESENCE_DIR + '/copy-' + colorScheme + '-' + width + '.png',
        });
      }
      await third.close();
      denied = false;
      paused = false;
    }
    paused = true;
    // The room ends before the browser notices that its shared stream
    // vanished. The next StartStream reports a missing stream.
    shared.forgetFirst();
    clients.values().next().value!.drop();
    await expect(a.status).toHaveText('Reconnecting…');
    await a.change({ width: 333 });
    await b.change({ height: 177 });
    await expect.poll(a.state).toMatchObject({ width: 333, height: 160, selected: true, dirty: true });
    await expect(page.locator('body')).toHaveAttribute('data-dirty', 'true');
    const away = await a.state();
    await expect.poll(() => shared.open()).toBe(2);
    delayVector = true;
    paused = false;
    await expect(a.status).toHaveText('Live');
    await a.change({ width: 345 });
    await expect(a.status).toHaveText('File save failed.');
    expect((await a.state()).dirty).toBe(true);
    releaseVector!();
    await expect.poll(a.state).toEqual({ ...away, width: 345, height: 177, dirty: false });
    await expect(page.locator('body')).toHaveAttribute('data-dirty', 'false');
    await expect.poll(b.state).toMatchObject({ width: 345, height: 177, dirty: false });
    await a.undo();
    await expect.poll(b.state).toMatchObject({ width: 333, height: 177 });
    await a.undo();
    await expect.poll(b.state).toMatchObject({ width: 320, height: 177 });
    paused = true;
    clients.values().next().value!.drop();
    await expect(b.status).toHaveText('Reconnecting…');
    await b.change({ height: 190 });
    await expect.poll(b.state).toMatchObject({ dirty: true });
    rooms.push(drawing({ roomBytes, roomDecoder }));
    paused = false;
    await expect(b.frame.getByText('Download copy')).toBeVisible();
    await expect(b.status).toHaveText('The file was replaced.');
    await expect(b.status).toHaveText('Live', { timeout: 10_000 });
    const downloads = second.waitForEvent('download', { timeout: 12_000 });
    await b.frame.getByText('Download copy').click();
    expect((await downloads).suggestedFilename()).toMatch(/\.fig$/);
    await expect(b.frame.getByText('Download copy')).toHaveCount(0);
    await expect.poll(b.state).toMatchObject({ width: undefined, dirty: false });
    readOnly = true;
    clients.values().next().value!.drop();
    await expect(a.status).toHaveText('Read-only', { timeout: 10_000 });
    expect(await a.frame.locator('body').evaluate(() =>
      (window as any).openPencil.getStore().state.hostRestrictions.readOnly)).toBe(true);
    const replacement = rooms.at(-1).id;
    await b.change({ width: 385 }, replacement);
    await expect.poll(() => a.state(replacement)).toMatchObject({ width: 385, dirty: false });
    expect(fileReads).toBe(4);
    // For a drawing above the size limit the editor takes the ordinary file route. Open the
    // recovered copy there and check the edit that never reached the runner.
    paused = true;
    for (const member of clients.values()) member.drop();
    await expect(b.status).toHaveText('Reconnecting…');
    await b.change({ height: 191 }, replacement);
    await expect.poll(() => b.state(replacement)).toMatchObject({ dirty: true });
    fileCopy = await (await downloads).path();
    const offline = await open(await context.newPage());
    await expect(offline.status).toHaveCount(0);
    // A later page can also exceed the room limit. Only a clean member
    // reopens the file. The editor keeps local work available for download.
    await expect(a.status).toHaveCount(0);
    await expect(b.status).toHaveText('Drawing closed');
    await expect(b.frame.getByText('Download copy')).toBeVisible();
    await expect.poll(() => b.state(replacement)).toMatchObject({ height: 191 });
    await expect.poll(() => fileReads).toBe(6);
    expect(await offline.frame.locator('body').evaluate(() => {
      const graph = (window as any).openPencil.getStore().graph;
      return graph.getChildren(graph.getPages()[0].id).find((n: any) => n.name === 'Subtotal')?.height;
    })).toBe(190);
  } finally {
    firstJoin.resolve();
    await Promise.all(context.pages().map(p => p.close()));
    await server.stop();
    await web.stop();
    for (const room of rooms) room.close();
  }
});
