// A signed-in window and a fresh sandboxed guest share no session state.
import { app, BrowserWindow, session } from 'electron';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { createServer } from 'node:http';
import { mkdtempSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { tmpdir } from 'node:os';
import { forwardBrowser } from '../browser-forward.mjs';

const profile = mkdtempSync(join(tmpdir(), 'studio-forward-check-'));
app.setPath('userData', profile);
app.on('quit', () => rmSync(profile, { recursive: true, force: true, maxRetries: 2 }));

async function run() {
  const calls = [];
  const studio = createServer(async (req, res) => {
    if (req.url === '/') return res.writeHead(200, { 'Set-Cookie': 'owner=fixture; HttpOnly; SameSite=Strict' }).end('Studio');
    if (req.url !== '/lgtm.v1.BrowserForwardService/ReadBrowserPage') return res.writeHead(404).end();
    let body = '';
    for await (const part of req) body += part;
    assert.ok(!req.headers.origin || req.headers.origin === 'http://' + req.headers.host);
    assert.notEqual(req.headers['sec-fetch-site'], 'cross-site');
    const input = JSON.parse(body);
    calls.push({ cookie: req.headers.cookie, target: input.target, grant: input.grant });
    const script = input.target === '/main.js';
    const content = script ? "document.title = 'Development site'" : '<script src="/main.js"></script>';
    res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({
      status: 200, grant: 'server-grant', contentType: script ? 'text/javascript' : 'text/html',
      body: Buffer.from(content).toString('base64'),
    }));
  });
  studio.listen(0, '127.0.0.1');
  await once(studio, 'listening');
  const guestSession = session.fromPartition('browser');
  const win = new BrowserWindow({ show: false });
  const guest = new BrowserWindow({ show: false, webPreferences: { session: guestSession, sandbox: true } });
  const controller = new AbortController();
  try {
    await win.loadURL('http://127.0.0.1:' + studio.address().port);
    const relay = await forwardBrowser({ win, guestSession, agentId: 'lead', connected: true,
      url: 'https://127.0.0.1:4179/app', signal: controller.signal });
    await guest.loadURL(relay.url);
    assert.equal(guest.webContents.getTitle(), 'Development site');
    assert.equal(await guest.webContents.executeJavaScript('document.cookie'), '');
    assert.deepEqual(calls.slice(0, 2), [
      { cookie: 'owner=fixture', target: undefined, grant: undefined },
      { cookie: 'owner=fixture', target: '/main.js', grant: 'server-grant' },
    ]);
    controller.abort();
    await assert.rejects(guestSession.fetch(relay.url));
    console.log('Signed-in relay, isolated guest, subresource and revocation passed.');
  } finally {
    controller.abort();
    guest.destroy();
    win.destroy();
    studio.close();
  }
}
app.whenReady().then(run).then(() => app.quit(), (error) => { console.error(error); app.exit(1); });
