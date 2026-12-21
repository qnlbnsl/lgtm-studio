import { createHash } from 'node:crypto';
import { createReadStream } from 'node:fs';
import { Agent, createServer, request } from 'node:http';
import { connect } from 'node:net';
import { join } from 'node:path';
import { websiteBundle } from './website-bundle.mjs';

const SECURE_HOST = /^(localhost|.+\.localhost|127(\.\d{1,3}){3}|\[::1\])$/i;
const HOP = new Set(['connection', 'keep-alive', 'proxy-connection', 'proxy-authenticate', 'proxy-authorization', 'te', 'trailer', 'upgrade']);

/** True for a plain HTTP address that Chromium does not treat as a secure context. */
export const needsLoopback = url => url.protocol === 'http:' && !SECURE_HOST.test(url.hostname);

// Chromium offers the microphone only to a secure context. A plain HTTP network
// address is not one, and a loopback address is. Each port of the server's host
// gets a loopback port of its own, so the website and its preview frames stay on
// one site and keep their same-site cookies. The server still sees its own
// address in Host, Origin and Referer.
//
// With a `bundles` folder, the website's own files come from a copy on this computer. The copy is
// downloaded from `website`, or from the server when no separate website is configured, and it is
// brought up to date each time the page loads. Calls, streams and previews still go to the server.
export function openLoopback(target, { bundles, website } = {}) {
  const sitePort = Number(target.port) || 80;
  const source = website ?? new URL(target.origin);
  const site = bundles && websiteBundle({ dir: join(bundles, createHash('sha256').update(source.href).digest('hex').slice(0, 32)), base: source });
  const host = target.hostname.replace(/^\[|\]$/g, '');
  // A connection per call: a kept connection that the server has closed would fail the next call.
  const agent = new Agent();
  const ports = new Map(), real = new Map(), tunnels = new Set();
  let closed = false;
  const realOrigin = port => new URL(`http://${target.hostname}:${port}`).origin;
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
        server.on('request', (req, res) => void forward(port, req, res).catch(() => res.destroy()));
        server.on('upgrade', (req, socket, head) => tunnel(port, req, socket, head));
        let retried = false;
        server.on('error', error => {
          if (retried) return reject(error);
          retried = true;
          server.listen(0, '127.0.0.1');
        });
        server.on('listening', () => {
          const origin = 'http://127.0.0.1:' + server.address().port;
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
    if (closed || url.protocol !== 'http:' || url.hostname !== target.hostname) return;
    const { origin } = await listen(Number(url.port) || 80);
    return origin + url.pathname + url.search + url.hash;
  }

  function toServer(req, port, upgrade) {
    const out = [];
    for (let i = 0; i < req.rawHeaders.length; i += 2) {
      const name = req.rawHeaders[i], lower = name.toLowerCase();
      let value = req.rawHeaders[i + 1];
      if (!upgrade && HOP.has(lower)) continue;
      if (lower === 'host') value = new URL(realOrigin(port)).host;
      else if (lower === 'origin') value = real.get(value) ?? value;
      else if (lower === 'referer') {
        try {
          const from = new URL(value);
          if (real.has(from.origin)) value = real.get(from.origin) + from.pathname + from.search;
        } catch { /* The server reads a malformed Referer as it arrived. */ }
      }
      out.push(name, value);
    }
    return out;
  }

  // Only this window's pages call a forwarder by its own loopback address.
  const own = req => req.headers.host === '127.0.0.1:' + req.socket.localPort;

  function send(req, res, entry) {
    const head = { etag: entry.etag, 'cache-control': 'no-cache' };
    if (req.headers['if-none-match'] === entry.etag) { res.writeHead(304, head).end(); return; }
    res.writeHead(200, { ...head, 'content-type': entry.type, 'content-length': entry.bytes });
    if (req.method === 'HEAD') { res.end(); return; }
    createReadStream(entry.file).on('error', () => res.destroy()).pipe(res);
  }

  async function forward(port, req, res) {
    if (!own(req)) { res.writeHead(421).end(); return; }
    if (site && port === sitePort && (req.method === 'GET' || req.method === 'HEAD')) {
      const path = req.url.split('?')[0];
      const entry = path === '/' || path === '/index.html' ? await site.page().catch(() => {}) : site.file(path.slice(1));
      if (res.destroyed) return;
      if (entry) { send(req, res, entry); return; }
    }
    const out = request({ host, port, method: req.method, path: req.url, headers: toServer(req, port, false), agent });
    out.on('response', async answer => {
      const head = [];
      for (let i = 0; i < answer.rawHeaders.length; i += 2) {
        const name = answer.rawHeaders[i], lower = name.toLowerCase();
        let value = answer.rawHeaders[i + 1];
        // The page's connection to the forwarder is not the forwarder's connection to the server.
        if (lower === 'connection' || lower === 'keep-alive') continue;
        if (lower === 'location' && /^http:\/\//i.test(value)) value = await local(value).catch(() => {}) ?? value;
        head.push(name, value);
      }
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

  function tunnel(port, req, socket, head) {
    if (!own(req)) { socket.destroy(); return; }
    const up = connect(port, host);
    const end = () => { tunnels.delete(end); up.destroy(); socket.destroy(); };
    tunnels.add(end);
    for (const side of [up, socket]) side.on('error', end).on('close', end);
    up.on('connect', () => {
      const sent = toServer(req, port, true);
      let text = `${req.method} ${req.url} HTTP/1.1\r\n`;
      for (let i = 0; i < sent.length; i += 2) text += `${sent[i]}: ${sent[i + 1]}\r\n`;
      up.write(text + '\r\n');
      if (head.length) up.write(head);
      up.pipe(socket);
      socket.pipe(up);
    });
  }

  return {
    local,
    /** The server's own address for one of this window's loopback origins, or the origin as given. */
    shown: origin => real.get(origin) ?? origin,
    /** True for an address at one of this window's loopback origins. */
    owns: address => { try { return real.has(new URL(address).origin); } catch { return false; } },
    /** Sends a session's other requests for the server's host to its loopback ports. */
    route(session) {
      session.webRequest.onBeforeRequest({ urls: ['http://*/*'] }, (details, answer) => {
        void local(details.url).then(redirectURL => answer(redirectURL ? { redirectURL } : {}), () => answer({}));
      });
    },
    // A redirected frame would count as cross-site and lose its same-site cookie, so the frame
    // itself navigates to the loopback address.
    frames(contents) {
      contents.on('will-frame-navigate', event => {
        let to;
        try { to = new URL(event.url); } catch { return; }
        if (event.isMainFrame || to.protocol !== 'http:' || to.hostname !== target.hostname) return;
        event.preventDefault();
        const frame = event.frame;
        void local(event.url).then(address => address && frame?.executeJavaScript(`location.replace(${JSON.stringify(address)})`)).catch(() => {});
      });
    },
    /** Closes every loopback port. It resolves once the ports are free again. */
    close() {
      closed = true;
      for (const end of [...tunnels]) end();
      agent.destroy();
      return Promise.all([...ports.values()].map(entry => entry.then(({ server }) => new Promise(done => {
        server.close(done);
        server.closeAllConnections();
      }), () => {})));
    },
  };
}
