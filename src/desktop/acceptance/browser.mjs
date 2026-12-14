// Run with the pinned Electron binary. Use local fixtures, a fake clipboard and a scripted consent dialog.
import { app, BrowserWindow, WebContentsView, session } from 'electron';
import { createServer } from 'node:http';
import { once } from 'node:events';
import { setTimeout as delay } from 'node:timers/promises';
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
const profile = mkdtempSync(join(tmpdir(), 'studio-browser-check-'));
app.setPath('userData', profile);
app.on('quit', () => rmSync(profile, { recursive: true, force: true, maxRetries: 2 }));
const desktop = join(import.meta.dirname, '..');
async function run() {
  const { attachBrowser, studioDestination } = await import(join(desktop, 'browser.mjs'));
  const { createBrowserAccess } = await import(join(desktop, 'browser-access.mjs'));
  const api = await import(join(desktop, 'browser-agent.mjs'));
  const access = createBrowserAccess({ ...api, dialog: { showMessageBox: async () => ({ response: 1 }) } });
  const away = createServer((_req, res) => res.writeHead(302, { location: target + '/back' }).end());
  const page = createServer((req, res) => {
    if (req.url === '/leaving') return res.writeHead(302, { location: 'http://127.0.0.1:' + away.address().port }).end();
    res.setHeader('X-Frame-Options', 'DENY');
    res.setHeader('content-type', 'text/html');
    res.end(
      '<title>Fixture ' +
        req.url.split('?')[0] +
        '</title><style>body{margin:0}button{width:120px;height:60px}</style><button id="launch" onclick="window.clicked=true"><span>Checkout</span></button><input type="password" value="private-value"/>',
    );
  });
  const host = createServer((req, res) => {
    res.setHeader('content-type', 'text/html');
    res.end('<script>studioBrowser.listen(s=>window.last=s);studioBrowser.command("start")</script>');
  });
  for (const http of [host, page, away]) {
    http.listen(0, '127.0.0.1');
    await once(http, 'listening');
  }
  const origin = 'http://127.0.0.1:' + host.address().port;
  const target = 'http://127.0.0.1:' + page.address().port;
  const win = new BrowserWindow({
    width: 1024,
    height: 840,
    webPreferences: {
      sandbox: true,
      contextIsolation: true,
      nodeIntegration: false,
      devTools: false,
      preload: join(desktop, 'browser-preload.cjs'),
    },
  });
  let picked = '';
  const isOwn = (u) => new URL(u).origin === origin;
  attachBrowser(
    win,
    { WebContentsView, session, access, clipboard: { writeText: (s) => (picked = s) } },
    isOwn,
    studioDestination({ url: origin }),
  );
  await win.loadURL(origin);
  win.setContentSize(1024, 840);
  const js = (code) => win.webContents.executeJavaScript(code);
  const cmd = (...args) => js('studioBrowser.command(...' + JSON.stringify(args) + ')');
  const agent = (...args) => js('studioBrowserAgent.command(...' + JSON.stringify(args) + ')');
  const state = () => js('window.last');
  const wait = async (fn, name) => {
    for (let i = 0; i < 90; i++) {
      if (await fn()) return;
      await delay(75);
    }
    console.log(await state());
    throw Error('timeout ' + name);
  };
  await wait(state, 'start');
  const first = (await state()).active;
  await cmd('open', target + '/a?code=private-value');
  await wait(async () => (await state()).tabs[0]?.title === 'Fixture /a', 'tab loaded');
  const bounds = (tab, w = 650, h = 450, vw = 0, vh = 0) =>
    cmd('bounds', { tab, x: 25, y: 70, width: w, height: h, viewportWidth: vw, viewportHeight: vh });
  await bounds(first);
  const view = win.contentView.children[0];
  const wc = view.webContents;
  const guest = (code) => wc.executeJavaScript(code);
  assert.equal(await guest('typeof window.studioBrowser'), 'undefined');
  await cmd('inspect');
  await wait(
    () => wc.isDevToolsOpened() && wc.devToolsWebContents?.getURL().startsWith('devtools://devtools/bundled/'),
    'opened DevTools',
  );
  console.log('DevTools active', await state(), wc.devToolsWebContents?.getURL().slice(0, 100));
  assert.ok(!win.webContents.isDevToolsOpened());
  await bounds(first, 195, 422, 390, 844);
  await delay(600);
  console.log('viewport', await guest('[innerWidth,innerHeight]'), view.getBounds());
  assert.deepEqual(await guest('[innerWidth,innerHeight]'), [390, 844]);
  await bounds(first, 517, 334, 517, 334);
  await delay(300);
  assert.deepEqual(await guest('[innerWidth,innerHeight]'), [517, 334]);
  await cmd('pick');
  await delay(300);

  const click = async (x, y) => {
    for (const type of ['mouseMove', 'mouseDown', 'mouseUp']) {
      wc.sendInputEvent({ type, x, y, button: 'left', clickCount: 1 });
      await delay(60);
    }
  };
  await click(22, 32);
  await wait(() => !!picked, 'picked');

  assert.ok(picked.includes('#launch') && picked.includes('Checkout') && !picked.includes('private-value'));
  assert.ok(!(await guest('window.clicked')));

  // The top layer sits above ordinary page overlays. Pick must consume even
  // the initial press and respect the scale of an emulated viewport.
  await bounds(first, 195, 422, 390, 844);
  await wait(async () => (await guest('innerWidth')) === 390, 'scaled modal');
  const [x, y] = await guest(`(() => {
    const dialog = document.createElement('dialog');
    const button = document.createElement('button');
    button.textContent = 'Confirm';
    button.onpointerdown = button.onclick = () => window.activated = true;
    dialog.append(button);
    document.body.append(dialog);
    dialog.showModal();
    const r = button.getBoundingClientRect();
    return [Math.round((r.left + r.width / 2) / 2), Math.round((r.top + r.height / 2) / 2)];
  })()`);
  picked = '';
  await cmd('pick');
  await wait(async () => (await state()).picking, 'pick on modal');
  await click(x, y);
  await wait(() => !!picked, 'modal selection');
  assert.ok(picked.includes('Confirm') && !await guest('window.activated'));
  await guest("document.querySelector('dialog').remove()");
  await cmd('pick');
  await delay(160);
  wc.sendInputEvent({ type: 'keyDown', keyCode: 'Escape' });
  wc.sendInputEvent({ type: 'keyUp', keyCode: 'Escape' });
  await wait(async () => !(await state()).picking, 'escape');
  await cmd('inspect');
  await wait(() => !wc.isDevToolsOpened(), 'devtools off');
  await bounds(first);
  await wait(async () => (await guest('innerWidth')) === 650, 'normal viewport');
  await guest('window.preserved=41');
  const grant = await agent('grant', { agentName: 'Test', agentId: 'first', tabId: 'studio' });
  assert.ok(grant.lease);
  const call = (action) => agent('run', { lease: grant.lease, agentId: 'first', action });
  {
    const read = await call({ action: 'read' });

    assert.ok(read.result.includes('Checkout') && !read.result.includes('private-value'));
    const button = result => JSON.parse(result.split('\n').find(line => line.startsWith('{') && line.includes('"click"')));
    const old = button(read.result);
    await guest("const other = document.createElement('button'); other.onclick = () => window.otherClicked = true; document.body.prepend(other)");
    assert.ok((await call(old)).error);
    assert.equal(await guest('!!window.otherClicked'), false);
    await guest('other.remove()');
    const current = button((await call({ action: 'read' })).result);
    await cmd('bounds');
    await wait(() => !view.getVisible(), 'hidden page');
    assert.ok((await call(current)).error);
    assert.ok((await call({ action: 'read' })).error);
    assert.equal(await guest('!!window.clicked'), false);
    await bounds(first);
    await wait(() => view.getVisible(), 'visible page');
    assert.ok((await call(button((await call({ action: 'read' })).result))).result);
    assert.equal(await guest('window.clicked'), true);
  }
  assert.ok((await state()).sharing);
  await cmd('new');
  const second = (await state()).active;
  assert.notEqual(first, second);
  assert.ok((await call({ action: 'read' })).error);
  await cmd('open', target + '/b');
  await wait(async () => (await state()).tabs[1]?.title === 'Fixture /b', 'second page');
  await bounds(second);
  await delay(120);
  assert.equal(win.contentView.children.length, 2);
  await cmd('select', first);
  await bounds(first);
  assert.equal(await guest('window.preserved'), 41);
  await cmd('remove', second);
  assert.equal(win.contentView.children.length, 1);
  const next = await agent('grant', { agentName: 'Test', agentId: 'first', tabId: 'studio' });
  assert.ok(next.lease);
  await cmd('open', target + '/leaving');
  await wait(() => wc.getURL() === target + '/back' && !wc.isLoadingMainFrame(), 'redirect chain');
  assert.equal((await state()).sharing, false);
  assert.ok((await agent('run', { lease: next.lease, agentId: 'first', action: { action: 'read' } })).error);
  await cmd('open', origin);
  await wait(async () => (await state()).error === 'invalid', 'blocked');
  await cmd('close');
  await wait(() => !win.contentView.children.length, 'closed');
  console.log('PASS tabs, inspector, viewport emulation, picker, access, blocked destination and cleanup');
  win.destroy();
  app.exit(0);
}
app
  .whenReady()
  .then(run)
  .catch((e) => {
    console.error(e);
    app.exit(1);
  });
