// Run with Electron, e.g. electron --ozone-platform=headless
// --ozone-override-screen-size=1280,800 --disable-gpu scripts/release/browser-smoke.mjs
import { app, BrowserWindow, WebContentsView, session } from 'electron';
import { createServer } from 'node:http';
import { once } from 'node:events';
import assert from 'node:assert/strict';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { setTimeout as wait } from 'node:timers/promises';
import { attachBrowser } from '../../src/client/electron/browser.mjs';

const profile = mkdtempSync(join(tmpdir(), 'studio-browser-'));
app.on('window-all-closed', () => {});
app.setPath('userData', profile);
app.once('quit', () => rmSync(profile, { recursive: true, force: true }));
const preload = fileURLToPath(new URL('../../src/client/electron/browser-preload.cjs', import.meta.url));
async function serve(handler) {
  const server = createServer(handler);
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  return 'http://127.0.0.1:' + server.address().port;
}

app.whenReady().then(async () => {
  const site = await serve((req, res) => {
    if (req.url === '/redirect') { res.writeHead(302, { location: host }); res.end(); return; }
    res.writeHead(200, { 'Content-Type': 'text/html', 'X-Frame-Options': 'DENY', 'Content-Security-Policy': "frame-ancestors 'none'" });
    res.end('<h1>hello ' + req.url + '</h1>');
  });
  const host = await serve((_req, res) => {
    res.writeHead(200, { 'Content-Type': 'text/html', 'Set-Cookie': 'studio=host-only; Path=/' });
    res.end('<h1>Studio</h1>');
  });
  const win = new BrowserWindow({ width: 1024, height: 768, frame: false, webPreferences: { sandbox: true, contextIsolation: true, preload } });
  attachBrowser(win, { WebContentsView, session }, url => new URL(url).origin === host);
  await win.loadURL(host);
  const run = code => win.webContents.executeJavaScript(code);
  await run('window.last={};window.off=studioBrowser.listen(s=>window.last=s);true');
  const send = (name, value) => run('studioBrowser.command(' + JSON.stringify(name) + ',' + JSON.stringify(value ?? null) + ')');
  async function until(check) {
    for (let i = 0; i < 150; i++) {
      if (await check()) return;
      await wait(40);
    }
    throw Error('Timed out with state ' + JSON.stringify(await run('window.last')));
  }
  const match = path => until(() => run('last.url===' + JSON.stringify(site + path) + '&&!last.loading&&!last.error'));
  await send('start');
  await until(() => run('!!last.active'));
  await send('bounds', { tab: await run('last.active'), x: 20, y: 30, width: 550, height: 400 });
  await send('open', site);
  await match('/');
  const guest = win.contentView.children.at(-1);
  assert(guest.getVisible());
  assert.equal(guest.getBounds().width, 550);
  const wc = guest.webContents;
  assert.equal(await wc.executeJavaScript('document.body.innerText'), 'hello /');
  assert.equal(await wc.executeJavaScript('typeof window.studioBrowser + typeof require + document.cookie'), 'undefinedundefined');
  await send('open', site + '/other');
  await match('/other');
  await send('back');
  await match('/');
  await send('forward');
  await match('/other');
  await wc.executeJavaScript('document.cookie="private=guest";localStorage.test="guest";true');
  await send('open', site + '/redirect');
  await until(() => run('last.error==="blocked"'));
  await send('bounds');
  await until(() => !guest.getVisible());
  await send('open', host);
  await until(() => run('last.error==="invalid"'));
  await send('close');
  await until(() => wc.isDestroyed());
  await send('open', site);
  await match('/');
  const fresh = win.contentView.children.at(-1).webContents;
  assert.equal(await fresh.executeJavaScript('document.cookie + (localStorage.test||"")'), '');
  win.destroy();
  await until(() => fresh.isDestroyed());
  console.log('Browser isolation, navigation, geometry and cleanup passed.');
  app.exit(0);
}).catch(error => { console.error(error); app.exit(1); });
