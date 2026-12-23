// Run with the pinned Electron binary: electron --ozone-platform=headless acceptance/loopback.mjs
// A stand-in Studio server listens at this computer's network address over plain HTTP.
// Chromium's fake device stands in for the microphone, and a scripted dialog gives consent.
import { app, BrowserWindow, session } from 'electron';
import { createHash } from 'node:crypto';
import { once } from 'node:events';
import { createServer } from 'node:http';
import { networkInterfaces, tmpdir } from 'node:os';
import assert from 'node:assert/strict';
import { join } from 'node:path';
import { PRODUCT, WEB_CONTRACT } from '../contract.mjs';
import { mkdtempSync, rmSync, writeSync } from 'node:fs';

const profile = mkdtempSync(join(tmpdir(), 'studio-loopback-check-'));
app.setPath('userData', profile);
app.on('quit', () => rmSync(profile, { recursive: true, force: true, maxRetries: 2 }));
app.commandLine.appendSwitch('use-fake-device-for-media-stream');
// The check closes its first window before it opens the next.
app.on('window-all-closed', () => {});
const desktop = join(import.meta.dirname, '..');

async function run() {
  const { attachConnect } = await import(join(desktop, 'connect.mjs'));
  const address = Object.values(networkInterfaces()).flat().find(a => a.family === 'IPv4' && !a.internal)?.address;
  assert.ok(address, 'this check needs a network address besides loopback');

  const seen = [];
  const site = createServer((req, res) => {
    const own = req.headers.host === new URL(origin).host && (!req.headers.origin || req.headers.origin === origin);
    seen.push(`${req.method} ${req.url} ${own ? 'own' : 'foreign ' + req.headers.host + ' ' + req.headers.origin}`);
    if (req.url === '/lgtm.v1.SessionService/GetServer') return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, services: ['lgtm.v1.ProjectService'] }));
    if (!own) return res.writeHead(403).end();
    if (req.url === '/sign-in') return res.writeHead(200, { 'set-cookie': 'lgtm_session=s; Path=/; HttpOnly; SameSite=Strict' }).end('in');
    if (req.url === '/who') return res.end(/lgtm_session=s/.test(req.headers.cookie ?? '') ? 'signed in' : 'signed out');
    res.setHeader('content-type', 'text/html');
    res.end('<title>Stand-in Studio</title>');
  });
  // One echoed binary message is enough to show the call's connection passes both ways.
  site.on('upgrade', (req, socket) => {
    if (req.url !== '/lgtm.v1.Voice/Call' || req.headers.origin !== origin || !/lgtm_session=s/.test(req.headers.cookie ?? '')) return socket.destroy();
    const accept = createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
    socket.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`);
    socket.once('data', frame => {
      const length = frame[1] & 127, mask = frame.subarray(2, 6);
      const payload = Buffer.from(frame.subarray(6, 6 + length).map((byte, i) => byte ^ mask[i % 4]));
      socket.write(Buffer.concat([Buffer.from([0x82, length]), payload]));
    });
  });
  // A preview frame keeps its key in a same-site cookie, as the display listener does over plain HTTP.
  const frames = createServer((req, res) => {
    if (req.url === '/?key=k') return res.writeHead(200, { 'set-cookie': 'lgtm_frame=k; Path=/; HttpOnly; SameSite=Lax', 'content-type': 'text/html' }).end('<title>Frame</title>');
    res.writeHead(/lgtm_frame=k/.test(req.headers.cookie ?? '') ? 200 : 404).end('frame cookie kept');
  });
  for (const http of [site, frames]) {
    http.listen(0, address);
    await once(http, 'listening');
  }
  const origin = `http://${address}:${site.address().port}`;

  // Without the loopback address, the page has no microphone to ask for.
  const plain = new BrowserWindow({ show: false, webPreferences: { session: session.fromPartition('plain-check', { cache: false }) } });
  await plain.loadURL(origin + '/');
  assert.deepEqual(await plain.webContents.executeJavaScript('[isSecureContext, typeof navigator.mediaDevices]'), [false, 'undefined']);
  plain.destroy();

  // Headless Chromium has no focused window. Consent still requires the window Connect opened.
  let win;
  class Focused extends BrowserWindow {
    constructor(options) { super(options); win = this; }
    isFocused() { return true; }
  }
  const prompts = [];
  const local = 'http://127.0.0.1:1/';
  let connect;
  const personal = {
    isDestroyed: () => false, show() {}, hide() {}, focus() {},
    webContents: { mainFrame: { url: local }, isDestroyed: () => false, ipc: { handle(_name, handler) { connect = handler; } } },
  };
  attachConnect(personal, {
    BrowserWindow: Focused, session, shell: { openExternal() {} }, attachBrowser() {},
    dialog: { async showMessageBox(_win, options) { prompts.push(options.detail); return { response: 1 }; } },
  }, url => url === local, new AbortController().signal);
  assert.equal(await connect({ senderFrame: personal.webContents.mainFrame }, origin + '/'), true);
  const page = win.webContents;
  const evaluate = code => page.executeJavaScript(code, true);

  // The page cannot rename the window that names its server.
  await evaluate(`document.title = 'Spoofed'; new Promise(resolve => setTimeout(resolve, 100))`);
  assert.equal(win.getTitle(), 'LGTM Studio · ' + origin);
  assert.match(page.getURL(), /^http:\/\/127\.0\.0\.1:\d+\/$/);
  assert.deepEqual(await evaluate('[isSecureContext, typeof navigator.mediaDevices.getUserMedia, window.studioServer.host]'),
    [true, 'function', new URL(origin).host]);

  // The server's strict cookie is set and sent, because the page calls its own loopback origin.
  assert.equal(await evaluate(`fetch('/sign-in', { method: 'POST' }).then(r => r.text())`), 'in');
  assert.equal(await evaluate(`fetch('/who').then(r => r.text())`), 'signed in');

  // The voice call's WebSocket reaches the server with the server's own origin and the session cookie.
  assert.deepEqual(await evaluate(`new Promise((resolve, reject) => {
    const socket = new WebSocket(location.origin.replace('http', 'ws') + '/lgtm.v1.Voice/Call');
    socket.binaryType = 'arraybuffer';
    socket.onopen = () => socket.send(new Uint8Array([1, 2, 3]));
    socket.onmessage = e => resolve([...new Uint8Array(e.data)]);
    socket.onerror = socket.onclose = () => reject(Error('the call connection closed'));
  })`), [1, 2, 3]);

  // The microphone opens after Studio's own prompt, which names the server and not the loopback address.
  assert.equal(await evaluate(`navigator.mediaDevices.getUserMedia({ audio: true }).then(stream => {
    const live = stream.getAudioTracks()[0].readyState;
    stream.getTracks().forEach(track => track.stop());
    return live;
  })`), 'live');
  assert.deepEqual(prompts, [origin]);

  // A preview frame that names another port of the server loads at loopback and keeps its cookie.
  const frame = `http://${address}:${frames.address().port}/?key=k`;
  await evaluate(`new Promise(resolve => {
    const frame = document.createElement('iframe');
    frame.setAttribute('sandbox', 'allow-scripts allow-popups allow-forms allow-same-origin');
    frame.onload = resolve;
    frame.src = ${JSON.stringify(frame)};
    document.body.appendChild(frame);
  })`);
  const inner = page.mainFrame.frames[0];
  assert.match(inner.url, /^http:\/\/127\.0\.0\.1:\d+\/\?key=k$/);
  assert.notEqual(new URL(inner.url).origin, new URL(page.getURL()).origin);
  assert.equal(await inner.executeJavaScript(`fetch('/next').then(r => r.status + ' ' + r.statusText)`), '200 OK');

  const loopbackFrame = inner.url;
  assert.equal(seen.some(line => line.includes('foreign')), false, seen.join('\n'));
  const closed = once(win, 'closed');
  win.destroy();
  await closed;
  await assert.rejects(fetch(loopbackFrame, { signal: AbortSignal.timeout(2000) }), 'closing the window closes its loopback ports');
  site.close();
  frames.close();
  writeSync(1, 'loopback check passed at ' + origin + '\n');
}

app.whenReady().then(run).then(() => app.exit(0), error => { writeSync(2, (error?.stack ?? error) + '\n'); app.exit(1); });
