// Drive the packaged website and editor through the desktop's own origin relay.
// Only the test coordinator uses stdin. Every drawing message goes through Studio.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { readFile } from 'node:fs/promises';
import { dirname } from 'node:path';
import { createInterface } from 'node:readline';
import { chromium, expect } from '@playwright/test';
import { fingerprint, openLoopback } from '../../../../client/electron/loopback.mjs';

const [, , target, pin, repository, file, worker, pids, source, checker] = process.argv;
const bridge = openLoopback(new URL(target), {
  root: process.env.LGTM_TEST_WEBSITE_ROOT, editorRoot: process.env.LGTM_TEST_EDITOR_ROOT,
  trust: certificate => fingerprint(certificate) === pin,
});
const browser = await chromium.launch({ args: ['--enable-unsafe-swiftshader'] });
const page = await browser.newPage({ colorScheme: 'dark', viewport: { width: 1800, height: 1000 } });
page.setDefaultTimeout(30_000);
const oversized = checker === 'oversize';
if (!oversized) page.on('pageerror', error => console.error(error.message));
let fileReads = 0;
page.on('response', response => {
  if (new URL(response.url()).pathname.endsWith('/files/app.fig') && response.status() === 200) fileReads++;
});
const frames = new Map();
let editor, ids, previous, saveToken;
let navigations = 0;
let peak = 0;
// The Go test hosts both Studio and the runner. Sample just the runner's
// drawing processes, including the separate exporter during a save.
function readIfPresent(path) {
  try { return readFileSync(path, 'utf8'); }
  catch (error) { if (error.code !== 'ENOENT' && error.code !== 'ESRCH') throw error; }
}
const memory = setInterval(() => {
  let total = 0;
  const processes = readIfPresent(pids);
  for (const pid of processes?.trim().split('\n') ?? []) {
    const stats = readIfPresent('/proc/' + pid + '/status');
    total += Number(stats?.match(/VmRSS:\s+(\d+)/)?.[1] ?? 0);
  }
  peak = Math.max(peak, total);
}, 100);
const status = () => editor.locator('[data-test-id="collab-room-status"]');
const live = () => expect(status()).toHaveText('Live', { timeout: 45_000 });
const clean = () => editor.waitForFunction(() => !window.openPencil.getStore().hasUnsavedChanges());
async function change(fields) {
  await editor.evaluate(([id, props]) => {
    const store = window.openPencil.getStore();
    store.select([id]);
    store.recordEdit({ label: 'Resize', ownStep: true }, () => store.graph.updateNode(id, props));
  }, [ids[0], fields]);
}
async function saveFile(width) {
  await change({ width });
  const response = page.waitForResponse(r => r.request().method() === 'PUT');
  await editor.evaluate(() => window.openPencil.getStore().saveFigFile());
  return response;
}
async function checked(height) {
  await live();
  await editor.waitForFunction(([ids, height]) => {
    const graph = window.openPencil.getStore().graph;
    const [a, b] = ids.map(id => graph.getNode(id));
    return a.name === 'Basket' && b.name === 'Shipping' && a.width === 421 && a.height === height;
  }, [ids, height]);
  await clean();
}
async function checkout(height) {
  // A fresh worker reads the actual file with no access to the live document or journal.
  await expect.poll(async () => !(await readFile(file)).equals(previous), { timeout: 45_000 }).toBe(true);
  previous = await readFile(file);
  if (checker) {
    const { checkImport } = await import(checker);
    return checkImport(source, previous, ids, height);
  }
  const requests = [{ op: 'open', document: previous.toString('base64') },
    ...ids.map(id => ({ op: 'call', actor: 'reader', canSave: false, tool: 'get_node', arguments: { id, depth: 0 } }))];
  const child = spawnSync(process.execPath, ['--permission', '--allow-fs-read=' + dirname(worker),
    '--disallow-code-generation-from-strings', worker], {
    input: requests.map(r => JSON.stringify(r)).join('\n') + '\n', encoding: 'utf8', timeout: 45_000,
  });
  assert.equal(child.status, 0, child.stderr.slice(-500));
  const [, a, b] = child.stdout.trim().split('\n').map(line => JSON.parse(line).result);
  assert.deepEqual([a.name, b.name, a.width, a.height], ['Basket', 'Shipping', 421, height]);
}

const list = () => editor.locator('[data-test-id="collab-presence-list"]').filter({ hasText: 'You' });
const trigger = mobile => editor.locator(mobile ? '[data-test-id="mobile-presence"]' : '[data-test-id="collab-everyone"]');
async function showList(mobile = false) {
  if (!await list().isVisible()) await trigger(mobile).click();
  await expect(list()).toBeVisible();
}
async function switchTo(index) {
  await editor.evaluate(i => {
    const store = window.openPencil.getStore();
    return store.switchPage(store.graph.getPages()[i].id);
  }, index);
  await editor.waitForFunction(i => {
    const store = window.openPencil.getStore();
    const page = store.graph.getPages()[i];
    return store.state.currentPageId === page.id && page.childIds.length > 0;
  }, index);
}
async function act(action, index, name) {
  switch (action) {
    case 'open': {
      await page.exposeFunction('mountFrame', async (path, kind) => {
        const frame = await bridge.openFrame(path, kind);
        frames.set(frame.url, frame);
        return frame.url;
      });
      await page.exposeFunction('releaseFrame', url => frames.get(url)?.close());
      await page.addInitScript(() => {
        if (window === window.top) {
          localStorage.setItem('lgtm:server', '/');
          window.studioFrames = { open: window.mountFrame, close: window.releaseFrame };
        }
      });
      const start = performance.now();
      await page.goto(await bridge.local(target) + '#/r/' + repository + '/design');
      const frame = page.locator('iframe[title="OpenPencil"]');
      await frame.waitFor();
      editor = await (await frame.elementHandle()).contentFrame();
      await expect(status()).toHaveText(checker === 'no-engine' ? /Joining…|Reconnecting…/ : 'Joining…', { timeout: 15_000 });
      assert.ok(await editor.evaluate(() => window.openPencil.getStore().state.hostRestrictions.readOnly));
      await editor.waitForFunction(() => {
        const store = window.openPencil.getStore();
        return store.graph.getPages()[0]?.childIds.length && !store.state.preparation;
      }, null, { timeout: oversized ? 120_000 : 30_000 });
      console.error('First page shown (ms)', Math.round(performance.now() - start), 'file reads', fileReads);
      assert.equal(fileReads, 1);
      if (checker === 'no-engine') {
        await expect(status()).toHaveCount(0, { timeout: 30_000 });
        assert.ok(performance.now() - start >= 20_000);
        assert.equal(await editor.evaluate(() => window.openPencil.getStore().state.hostRestrictions.readOnly), false);
        ids = await editor.evaluate(() => window.openPencil.getStore().graph.getPages()[0].childIds);
        const saved = await saveFile(421);
        assert.equal(saved.status(), 204);
        saveToken = saved.headers().etag;
        assert.ok(saveToken);
        await clean();
        return [];
      }
      if (oversized) {
        await expect(status()).toHaveCount(0);
        assert.ok(await editor.evaluate(() => {
          const store = window.openPencil.getStore();
          if (store.state.hostRestrictions.readOnly || store.graph.nodes.size < 150000) return false;
          const id = store.graph.getPages()[0].childIds[0];
          store.recordEdit({ label: 'Rename', ownStep: true }, () => store.graph.updateNode(id, { name: 'Edited' }));
          return store.graph.getNode(id).name === 'Edited' && store.hasUnsavedChanges();
        }));
        console.error('File editable (ms)', Math.round(performance.now() - start));
        return [];
      }
      await live();
      page.on('framenavigated', frame => { if (frame === editor || frame === page.mainFrame()) navigations++; });
      const url = new URL(editor.url());
      assert.ok(url.hostname.endsWith('.localhost'));
      assert.equal(url.searchParams.get('lgtm_room'), new URL(page.url()).origin);
      ids = await editor.evaluate(() => window.openPencil.getStore().graph.getPages()[0].childIds);
      console.error('Open through Live (ms)', Math.round(performance.now() - start), 'screens', ids.length);
      if (!checker) assert.equal(ids.length, 400);
      ids = ids.slice(checker ? -1 : -2);
      return ids;
    }
    case 'stale': {
      const refused = await saveFile(422);
      assert.equal(refused.request().headers()['if-match'], saveToken);
      assert.equal(refused.status(), 412);
      assert.ok(await editor.evaluate(() => window.openPencil.getStore().hasUnsavedChanges()));
      await page.reload();
      const frame = page.locator('iframe[title="OpenPencil"]');
      editor = await (await frame.elementHandle()).contentFrame();
      await live();
      break;
    }
    case 'next': {
      const next = performance.now();
      await switchTo(3);
      ids.push(await editor.evaluate(() => window.openPencil.getStore().graph.getPages()[3].childIds.at(-1)));
      console.error('Further page (ms)', Math.round(performance.now() - next));
      return ids;
    }
    case 'visible': {
      const sent = performance.now();
      await editor.waitForFunction(([id, name]) => window.openPencil.getStore().graph.getNode(id).name === name, [ids[index], name]);
      console.error('Agent update reached the graph (ms)', Math.round(performance.now() - sent));
      await expect(editor.locator('[data-test-id="layers-item"]').filter({ hasText: name }).first()).toBeVisible();
      await editor.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      break;
    }
    case 'layouts': {
      const frame = page.locator('iframe[title="OpenPencil"]');
      for (const layout of ['desktop', 'mobile']) {
        if (layout === 'mobile') {
          await frame.evaluate(el => el.style.width = '680px');
          await editor.locator('[data-test-id="mobile-ribbon-layers"]').click();
          const layers = editor.locator('[data-test-id="mobile-drawer-layers"]');
          await expect(layers.locator('[data-test-id="layers-item"]').filter({ hasText: 'Delivery' }).first()).toBeVisible();
        }
        await showList(layout === 'mobile');
        await expect(list().locator('[data-slot="person"]')).toHaveCount(3);
        await expect(list().locator('[data-slot="agent"]')).toHaveCount(0);
        for (const [i, agent] of index.entries()) {
          const row = list().locator('[data-slot="person"]').filter({
            has: editor.getByText(agent.slice(0, 40), { exact: true }),
          });
          await expect(row).toContainText(i ? 'Delivery' : 'Cart');
        }
        await page.mouse.move(10, 10);
        await expect(editor.locator('[data-test-id="collab-peer-card"]')).toHaveCount(0);
        if (process.env.LGTM_PRESENCE_DIR) await frame.screenshot({
          path: process.env.LGTM_PRESENCE_DIR + '/' + (checker ? 'import-' : '') + layout + '.png',
        });
        await trigger(layout === 'mobile').click();
        await expect(list()).not.toBeVisible();
      }
      await frame.evaluate(el => el.style.width = '100%');
      if (checker) await switchTo(0);
      break;
    }
    case 'person':
      await change({ width: 421 });
      await clean();
      break;
    case 'offline':
      await expect(status()).toHaveText('Reconnecting…', { timeout: 15_000 });
      await expect(page.getByText(/network error/i)).toHaveCount(0);
      if (process.env.LGTM_PRESENCE_DIR) {
        const frame = page.locator('iframe[title="OpenPencil"]');
        await frame.evaluate(el => el.style.width = '680px');
        await expect(trigger(true)).toBeVisible();
        await expect(status()).toHaveText('Reconnecting…');
        await frame.screenshot({ path: process.env.LGTM_PRESENCE_DIR + '/' + (checker ? 'import-' : '') + 'reconnecting.png' });
        await frame.evaluate(el => el.style.width = '100%');
      }
      await change({ height: 831 });
      await editor.waitForFunction(() => window.openPencil.getStore().hasUnsavedChanges());
      break;
    case 'rejoined':
      await checked(831);
      break;
    case 'pending':
      await change({ height: 864 });
      await clean();
      previous = await readFile(file);
      break;
    case 'disk':
      await checkout(864);
      break;
    case 'recovered':
      await checked(864);
      break;
    case 'undo':
      await editor.evaluate(() => window.openPencil.getStore().undo.undo());
      await checked(831);
      await checkout(831);
      assert.equal(frames.size, 1);
      assert.equal(navigations, 0);
      assert.ok(peak > 0);
      console.error('Peak sampled room and exporter resident memory (KiB)', peak);
      break;
    default: throw Error(action);
  }
  return [];
}
try {
  for await (const line of createInterface({ input: process.stdin })) {
    console.log(JSON.stringify(await act(...JSON.parse(line))));
  }
} catch (error) {
  if (!oversized) console.error('Website', (await page.locator('body').innerText()).slice(0, 450));
  if (editor && !oversized) console.error('Editor', (await editor.locator('body').innerText()).slice(0, 230));
  console.error(oversized ? 'Private drawing check failed at ' + error.stack.match(/live-editor.mjs:\d+/)?.[0] : error.stack.slice(0, 1100));
  process.stdin.destroy();
  process.exitCode = 1;
} finally {
  clearInterval(memory);
  await browser.close();
  await bridge.close();
}
