import { once } from 'node:events';
import { createHash, randomUUID } from 'node:crypto';
import { Agent, createServer, request } from 'node:http';
import { connect } from 'node:net';
import * as tls from 'node:tls';
import { isolateFrame, serveInterface, servicePath } from './hosting.mjs';

const SECURE_HOST = /^(localhost|.+\.localhost|127(\.\d{1,3}){3}|\[::1\])$/i;
const HOP = new Set(['connection', 'keep-alive', 'proxy-connection', 'proxy-authenticate', 'proxy-authorization', 'te', 'trailer', 'upgrade']);

// Studio accepts the authorities of this computer as well as the ones that Node carries.
let known;
const authorities = () => known ??= [...tls.getCACertificates('default'), ...tls.getCACertificates('system')];

/** A certificate's fingerprint as Chromium writes it, such as "sha256/…". */
export const fingerprint = certificate => 'sha256/' + createHash('sha256').update(certificate.raw).digest('base64');

/** True for a plain HTTP address that Chromium does not treat as a secure context. */
export const needsLoopback = url => url.protocol === 'http:' && !SECURE_HOST.test(url.hostname);

// Chromium offers the microphone only to a secure context. A plain HTTP network
// address is not one, and a loopback address is. Each port of the server's host
// gets a loopback port of its own, so the website and its preview frames stay on
// one site and keep their same-site cookies. The server still sees its own
// address in Host, Origin and Referer.
//
// With a root, the packaged interface answers at the website's port, and only the routes of the
// service reach the server. An editor always gets a separate local origin. A preview can
// use one when its secure display port is out of reach.
export function openLoopback(target, { root, editorRoot, trust } = {}) {
  const secure = target.protocol === 'https:', usualPort = secure ? 443 : 80;
  const website = Number(target.port) || usualPort;
  // A proxy can serve the service under a path. The interface is at / here, so the path goes back on.
  const folder = root ? target.pathname.replace(/\/+$/, '') : '';
  const serverPath = (port, path) => port === website ? folder + path : path;
  const host = target.hostname.replace(/^\[|\]$/g, '');
  // A connection per call: a kept connection that the server has closed would fail the next call.
  // An idle connection closes here long before a server or a proxy would close it.
  const agent = new Agent(secure ? { keepAlive: true, timeout: 30000 } : {});
  // The agent keeps a verified connection for the next call. It takes the socket from the callback only.
  if (secure) agent.createConnection = ({ port }, done) => { dial(port, done); return undefined; };
  const relays = new Map();
  const ports = new Map(), real = new Map(), tunnels = new Set();
  let closed = false;
  const realOrigin = port => new URL(`${target.protocol}//${target.hostname}:${port}`).origin;
  // The website keeps its settings by origin. A server's port therefore gets the same loopback
  // port at every launch, and another free port only while that one is taken.
  const usual = port => 20000 + createHash('sha256').update(realOrigin(port)).digest().readUInt32BE(0) % 40000;

  function listen(port) {
    let entry = ports.get(port);
    if (!entry) {
      entry = new Promise((resolve, reject) => {
        const server = createServer();
        // A slow upload is the server's to limit, as it is without the forwarder.
        server.requestTimeout = 0;
        server.on('request', (req, res) => forward(port, req, res));
        server.on('upgrade', (req, socket, head) => tunnel(port, req, socket, head));
        let retried = false;
        server.on('error', error => {
          if (retried) return reject(error);
          retried = true;
          server.listen(0, '127.0.0.1');
        });
        server.on('listening', () => {
          const origin = 'http://127.0.0.1:' + /** @type {import('node:net').AddressInfo} */ (server.address()).port;
          real.set(origin, realOrigin(port));
          if (closed) server.close();
          resolve({ server, origin });
        });
        server.listen(usual(port), '127.0.0.1');
      });
      entry.catch(() => ports.delete(port));
      ports.set(port, entry);
    }
    return entry;
  }

  /** The loopback address of an address at the server's host, or nothing for any other address. */
  async function local(address) {
    let url;
    try { url = new URL(address); } catch { return; }
    // A server at 127.0.0.1 shares its host with the forwarders, and theirs is already the address to use.
    if (real.has(url.origin)) return;
    const port = Number(url.port) || usualPort;
    if (closed || url.protocol !== target.protocol || url.hostname !== target.hostname || (secure && port !== website)) return;
    const { origin } = await listen(port);
    const inside = folder && port === website && (url.pathname + '/').startsWith(folder + '/');
    return origin + (inside ? url.pathname.slice(folder.length) || '/' : url.pathname) + url.search + url.hash;
  }

  function toServer(req, port, upgrade, frame) {
    const out = [];
    for (let i = 0; i < req.rawHeaders.length; i += 2) {
      const name = req.rawHeaders[i], lower = name.toLowerCase();
      let value = req.rawHeaders[i + 1];
      if (lower === 'x-lgtm-frame' || (!upgrade && HOP.has(lower))) continue;
      if (frame) {
        if (lower === 'authorization' || lower === 'proxy-authorization' || lower === 'referer' ||
            lower === 'forwarded' || lower.startsWith('x-forwarded-')) continue;
        if (lower === 'cookie') {
          value = value.split(';').filter(part => !/^\s*(?:(?:__Host-)?lgtm_(?:cross_site_)?session\s*=|lgtm_frame_)/.test(part)).join(';').trim();
          if (!value) continue;
        }
      }
      if (lower === 'host') value = new URL(realOrigin(port)).host;
      else if (lower === 'origin') value = frame ? target.origin : real.get(value) ?? value;
      else if (lower === 'referer') {
        try {
          const from = new URL(value);
          if (real.has(from.origin)) value = real.get(from.origin) + from.pathname + from.search;
        } catch { /* The server reads a malformed Referer as it arrived. */ }
      }
      out.push(name, value);
    }
    if (frame) out.push('X-Lgtm-Frame', frame.key);
    return out;
  }

  // Only this window's pages call a forwarder by its own loopback address.
  function own(req, frame) {
    if (!frame) return req.headers.host === '127.0.0.1:' + req.socket.localPort;
    if (req.headersDistinct.host?.length !== 1 || req.headers.host !== frame.host ||
        (req.headers.origin && req.headers.origin !== frame.origin)) return false;
    if (frame.editor && req.method === 'PUT' &&
        (req.headersDistinct.origin?.length !== 1 || req.headers.origin !== frame.origin)) return false;
    // Keep the request inside the fixed prefix even through a path-normalizing proxy.
    const path = req.url.split('?', 1)[0].replace(/%2f/ig, '/');
    return path.startsWith('/') && !path.startsWith('//') && !/[\\#]/.test(path) &&
      !/(?:^|\/)(?:\.|%2e){1,2}(?:\/|$)|%5c/i.test(path);
  }

  // A connection carries nothing before the server's certificate is accepted.
  function dial(port, done) {
    if (!secure) {
      const socket = connect(port, host);
      socket.once('error', done).once('connect', () => { socket.off('error', done); done(null, socket); });
      return socket;
    }
    const socket = tls.connect({ host, port, servername: /^[\d.]+$|:/.test(host) ? undefined : host, ca: authorities(),
      ALPNProtocols: ['http/1.1'], rejectUnauthorized: false });
    socket.once('error', done).once('secureConnect', async () => {
      const known = socket.authorized || (trust && await Promise.resolve(trust(socket.getPeerX509Certificate())).catch(() => false));
      socket.off('error', done);
      if (known && !socket.destroyed) return done(null, socket);
      // The caller may already be gone, so the end of this connection has no other listener.
      socket.on('error', () => {}).destroy();
      done(new Error('The certificate of the server is not trusted.'));
    });
    return socket;
  }

  function forward(port, req, res, frame = undefined) {
    if (!frame && port === website) isolateFrame(req, res);
    if (!own(req, frame)) { res.writeHead(421).end(); return; }
    const path = req.url.split('?', 1)[0];
    const assetRoot = frame?.editor && !path.startsWith('/files/') ? editorRoot
      : !frame && port === website && !servicePath(path) ? root : undefined;
    if (assetRoot) {
      if (frame) res.setHeader('Content-Security-Policy', "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; " +
        "style-src 'self' 'unsafe-inline'; worker-src 'self' blob:; img-src 'self' blob: data:; " +
        "connect-src 'self' blob: data:; font-src 'self' blob: data:; object-src 'none'; base-uri 'none'");
      serveInterface(assetRoot, path, req, res).catch(() => { if (res.headersSent) res.destroy(); else res.writeHead(502).end(); });
      return;
    }
    // The editor's query contains its local file address. The relay already carries the key.
    const remote = frame ? frame.prefix + (frame.editor ? path : req.url) : serverPath(port, req.url);
    const out = request({ host, port, method: req.method, path: remote, headers: toServer(req, port, false, frame), agent });
    out.on('response', async answer => {
      const head = [];
      for (let i = 0; i < answer.rawHeaders.length; i += 2) {
        const name = answer.rawHeaders[i], lower = name.toLowerCase();
        let value = answer.rawHeaders[i + 1];
        // The page's connection to the forwarder is not the forwarder's connection to the server.
        if (lower === 'connection' || lower === 'keep-alive') continue;
        if (frame && lower === 'content-security-policy') {
          // A proxy can combine its sandbox and the server's into one header.
          value = value.split(',').filter(policy => policy.trim() !== 'sandbox allow-scripts allow-popups allow-forms').join(',');
          if (!value) continue;
        }
        if (frame && lower === 'cache-control' && answer.headers['x-lgtm-frame-cache']) continue;
        if (frame && (lower === 'x-lgtm-frame-policy' || lower === 'x-lgtm-frame-cache')) {
          head.push(lower === 'x-lgtm-frame-policy' ? 'Content-Security-Policy' : 'Cache-Control', value);
          continue;
        }
        if (!frame && lower === 'location' && /^https?:\/\//i.test(value)) value = await local(value).catch(() => {}) ?? value;
        head.push(name, value);
      }
      // Only packaged code may run on the editor's clipboard-enabled origin.
      if (frame?.editor && editorRoot) head.push('Content-Security-Policy', 'sandbox');
      res.writeHead(answer.statusCode, answer.statusMessage, head);
      // A stream's head reaches the page before its first message.
      res.flushHeaders();
      answer.pipe(res);
      // A response that the server drops ends for the page as well, so the website reconnects.
      answer.on('close', () => { if (!answer.complete) res.destroy(); });
    });
    out.on('error', () => { if (res.headersSent) res.destroy(); else res.writeHead(502).end(); });
    // A page that leaves a stream also ends it at the server.
    res.on('close', () => { if (!res.writableFinished) out.destroy(); });
    req.pipe(out);
  }

  function tunnel(port, req, socket, head, frame = undefined) {
    if (!own(req, frame) || (frame
      ? req.headersDistinct.origin?.length !== 1 || req.headers.origin !== frame.origin || req.headers.upgrade?.toLowerCase() !== 'websocket'
      : root && port === website && !servicePath(req.url))) { socket.destroy(); return; }
    const end = () => { tunnels.delete(end); up?.destroy(); socket.destroy(); };
    let up;
    tunnels.add(end);
    socket.on('error', end).on('close', end);
    up = dial(port, error => {
      if (error || socket.destroyed) return end();
      up.on('error', end).on('close', end);
      const sent = toServer(req, port, true, frame);
      let text = `${req.method} ${frame ? frame.prefix + req.url : serverPath(port, req.url)} HTTP/1.1\r\n`;
      for (let i = 0; i < sent.length; i += 2) text += `${sent[i]}: ${sent[i + 1]}\r\n`;
      up.write(text + '\r\n');
      if (head.length) up.write(head);
      up.pipe(socket);
      socket.pipe(up);
    });
  }

  // The random hostname is checked on every request. It also keeps the product's cookies
  // and browser storage apart from Studio and from a later frame that reuses the port.
  async function openFrame(path, kind = undefined) {
    const key = typeof path === 'string' && /^\/frames\/([a-z2-7]{52})\/$/.exec(path)?.[1];
    const editor = kind === 'editor';
    if ((!secure && !editor) || closed || !key) return;
    const server = createServer();
    server.requestTimeout = 0;
    server.listen(0, '127.0.0.1');
    await once(server, 'listening');
    if (closed) { server.close(); return; }
    const port = /** @type {import('node:net').AddressInfo} */ (server.address()).port;
    const host = randomUUID() + '.localhost:' + port;
    const origin = 'http://' + host;
    const prefix = target.pathname.replace(/\/+$/, '') + path.slice(0, -1);
    const frame = { host, origin, prefix, key, editor };
    const sockets = new Set();
    server.on('connection', socket => {
      sockets.add(socket);
      socket.once('close', () => sockets.delete(socket));
    });
    server.on('request', (req, res) => forward(website, req, res, frame));
    if (!editor) server.on('upgrade', (req, socket, head) => tunnel(website, req, socket, head, frame));
    function close() {
      if (!relays.delete(origin)) return;
      server.close();
      // Upgraded connections are no longer included in closeAllConnections.
      for (const socket of sockets) socket.destroy();
    }
    relays.set(origin, { close, editor: editor && !!editorRoot });
    return { url: origin + '/', close };
  }

  // Only the trusted main document may request a frame. A late open or release must
  // never take over a newer frame, including across a document reload.
  function attachFrames(contents, owns) {
    // A drawing stays mounted while the user looks at a product preview.
    const slots = new Map();
    function reset() {
      for (const slot of slots.values()) slot.frame?.close();
      slots.clear();
    }
    contents.on('did-navigate', reset);
    contents.on('render-process-gone', reset);
    contents.once('destroyed', reset);
    contents.ipc.handle('studio:frame', async (event, action, value, kind) => {
      if (closed || !event.senderFrame || event.senderFrame !== contents.mainFrame || !owns(event.senderFrame.url)) return;
      if (action === 'close') {
        for (const [key, slot] of slots) {
          if (!slot.frame || slot.frame.url !== value) continue;
          slot.frame.close();
          slots.delete(key);
        }
        return;
      }
      if (action !== 'open') return;
      const key = kind === 'editor' ? 'editor' : 'preview';
      slots.get(key)?.frame?.close();
      const slot = { frame: undefined };
      slots.set(key, slot);
      const opened = await openFrame(value, kind);
      if (slots.get(key) !== slot || closed) return opened?.close();
      slot.frame = opened;
      return opened?.url;
    });
  }

  return {
    local, openFrame, attachFrames,
    isEditor: address => relays.get(URL.parse(address)?.origin)?.editor === true,
    /** The server's own address for one of this window's loopback origins, or the origin as given. */
    shown: origin => real.get(origin) ?? origin,
    /** True for an address at one of this window's loopback origins. */
    owns: address => { try { const { origin } = new URL(address); return real.has(origin) || relays.has(origin); } catch { return false; } },
    /** Sends a session's other requests for the server's host to its loopback ports. */
    route(session) {
      session.webRequest.onBeforeRequest({ urls: [target.protocol + '//*/*'] }, (details, answer) => {
        void local(details.url).then(redirectURL => answer(redirectURL ? { redirectURL } : {}), () => answer({}));
      });
    },
    // A redirected frame would count as cross-site and lose its same-site cookie, so the frame
    // itself navigates to the loopback address.
    frames(contents) {
      contents.on('will-frame-navigate', event => {
        let to;
        try { to = new URL(event.url); } catch { return; }
        if (event.isMainFrame || secure || to.protocol !== 'http:' || to.hostname !== target.hostname) return;
        event.preventDefault();
        const frame = event.frame;
        void local(event.url).then(address => address && frame?.executeJavaScript(`location.replace(${JSON.stringify(address)})`)).catch(() => {});
      });
    },
    /** Closes every loopback port. It resolves once the ports are free again. */
    close() {
      closed = true;
      for (const { close } of relays.values()) close();
      for (const end of [...tunnels]) end();
      agent.destroy();
      return Promise.all([...ports.values()].map(entry => entry.then(({ server }) => new Promise(done => {
        server.close(done);
        server.closeAllConnections();
      }), () => {})));
    },
  };
}
