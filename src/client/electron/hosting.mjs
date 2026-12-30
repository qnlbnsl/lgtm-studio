import { once } from 'node:events';
import { createReadStream } from 'node:fs';
import { realpath, stat } from 'node:fs/promises';
import { createServer, request } from 'node:http';
import { connect } from 'node:net';
import { extname, join, sep } from 'node:path';
import { pipeline } from 'node:stream/promises';
import { voiceCall } from './calls.mjs';

const loopback = '127.0.0.1';
const types = {
  '.html': 'text/html; charset=utf-8', '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8', '.mjs': 'text/javascript; charset=utf-8',
  '.json': 'application/json', '.webmanifest': 'application/manifest+json',
  '.wasm': 'application/wasm', '.txt': 'text/plain; charset=utf-8',
  '.woff2': 'font/woff2', '.woff': 'font/woff', '.ttf': 'font/ttf', '.otf': 'font/otf',
  '.svg': 'image/svg+xml', '.png': 'image/png', '.ico': 'image/x-icon', '.gif': 'image/gif',
  '.webp': 'image/webp', '.jpeg': 'image/jpeg', '.jpg': 'image/jpeg', '.avif': 'image/avif',
};

async function asset(root, path) {
  try {
    const name = decodeURIComponent(path === '/' ? '/index.html' : path);
    if (!name.startsWith('/') || /[\\:\0]/.test(name) ||
        name.slice(1).split('/').some(part => !part || part.startsWith('.'))) return;
    const file = await realpath(join(root, name));
    if (!file.startsWith(root + sep)) return;
    const info = await stat(file);
    if (info.isFile()) return { file, size: info.size };
  } catch {
    // A malformed escape, missing file or inaccessible path is a miss.
  }
}

async function bundle(resources, name) {
  const root = await realpath(join(resources, name)).catch(() => null);
  if (!root || !await asset(root, '/')) throw new Error(`The packaged ${name} site is missing its index.html.`);
  return root;
}

// The routes that a Studio server answers itself. Every other path is a file of the packaged interface.
const publicPath = path => path === '/healthz' || /^\/install\/[\w-][\w.-]*(\/[\w-][\w.-]*)*$/.test(path);
// A recorded page has its key in the path. A path that leaves the page is none of the server's.
const framePath = path => /^\/frames\/[a-z2-7]{52}\/(?!(.*\/)?(\.|%2e){1,2}(\/|$))/i.test(path);
export const servicePath = path => publicPath(path) || framePath(path) || path === '/mcp' || /^\/lgtm\.v1\.\w+\/\w+$/.test(path) ||
  /^\/github\/app\/(created|installed|authorized)$/.test(path);

/** Every answer below /frames/, also a refusal, keeps the page out of the website's origin. */
export function isolateFrame(req, res) {
  if (/^\/frames(\/|\?|$)/.test(req.url)) res.setHeader('content-security-policy', 'sandbox allow-scripts allow-popups allow-forms');
}

/**
 * The folder of the packaged interface. Without one, a checkout opens the address of a development
 * server, so an edit reloads.
 */
export async function packagedInterface(resources, required, name = 'web') {
  if (!required && !await asset(await realpath(join(resources, name)).catch(() => '/nonexistent'), '/')) return;
  return bundle(resources, name);
}

/** False when the packaged interface is gone, because the app was moved or replaced while it runs. */
export const interfacePresent = async root => !!await asset(root, '/');

/** Answers a path of the interface with a file of the bundle, or 404. */
export async function serveInterface(root, path, req, res) {
  if (req.method !== 'GET' && req.method !== 'HEAD') {
    return res.writeHead(405, { allow: 'GET, HEAD' }).end();
  }
  const entry = await asset(root, path);
  if (!entry) return res.writeHead(404).end();
  res.writeHead(200, {
    'content-type': types[extname(entry.file).toLowerCase()] ?? 'application/octet-stream',
    'content-length': entry.size,
    'x-content-type-options': 'nosniff',
    'referrer-policy': 'no-referrer',
    'cache-control': 'no-cache',
  });
  if (req.method === 'HEAD') return res.end();
  await pipeline(createReadStream(entry.file), res);
}

// The browser and Go have separate HTTP connections. Keep repeated Set-Cookie values intact.
function endToEnd(headers) {
  const copy = { ...headers };
  for (const item of headers.connection?.split(',') ?? []) delete copy[item.trim().toLowerCase()];
  for (const name of ['connection', 'keep-alive', 'proxy-connection', 'proxy-authenticate',
    'proxy-authorization', 'te', 'trailer', 'transfer-encoding', 'upgrade']) delete copy[name];
  return copy;
}

// Connect first and then check the original child's private pipe. A replacement
// listener racing the exit event must never receive even the request headers.
function verifiedConnection(port, verify, signal) {
  return (_options, done) => {
    const socket = connect({ host: loopback, port });
    // Bound only the handshake. An established watch may be silent indefinitely.
    let pending = true;
    const timer = setTimeout(fail, 10000);
    function finish(ok) {
      if (!pending) return;
      pending = false;
      clearTimeout(timer);
      signal.removeEventListener('abort', fail);
      socket.off('end', fail);
      socket.off('close', fail);
      if (!ok || socket.destroyed || socket.readableEnded || signal.aborted) {
        socket.destroy();
        done(new Error('Server unavailable.'));
      } else {
        socket.off('error', fail);
        done(null, socket);
      }
    }
    function fail() { finish(false); }
    socket.once('error', fail);
    socket.once('end', fail);
    socket.once('close', fail);
    signal.addEventListener('abort', fail, { once: true });
    socket.once('connect', () => {
      Promise.resolve().then(verify).then(() => finish(true), fail);
    });
    // The socket is supplied only through done after verification.
    return undefined;
  };
}

function upstream(backend, res, path, headers, body, deadline) {
  const cancelled = new AbortController();
  const signal = AbortSignal.any([backend.signal, cancelled.signal, ...(deadline ? [deadline] : [])]);
  signal.throwIfAborted();
  if (res.destroyed) throw new Error('Website request cancelled.');
  return new Promise((resolve, reject) => {
    // Only a port comes from configuration. A browser URL or proxy setting cannot select a host.
    const { port, verify } = backend;
    const call = request({
      hostname: loopback, port, signal, path, headers, method: body?.method ?? 'GET',
      ...(verify ? { createConnection: verifiedConnection(port, verify, signal) } : { agent: false }),
    }, resolve);
    call.on('error', reject);
    res.once('close', () => cancelled.abort());
    if (body) return body.pipe(call);
    call.setTimeout(10000, () => call.destroy());
    call.end();
  });
}

async function website(root, backend, authorize, path, req, res) {
  if (backend.signal.aborted || !backend.ready()) return res.writeHead(503, { 'cache-control': 'no-store' }).end();
  const host = req.headers.host;
  const forwarded = { host, 'x-forwarded-host': host, 'x-forwarded-proto': 'http' };
  // The Add runner screen probes the installer at its own origin before offering a command.
  const publicRoute = publicPath(path);
  if (!publicRoute) {
    // Match Caddy's website admission check, including the effective website port.
    const admission = await upstream(backend, res, '/internal/website-access', forwarded);
    admission.resume();
    if (admission.statusCode !== 204) return res.writeHead(503, { 'cache-control': 'no-store' }).end();
    if (res.destroyed) return;
  }

  const frame = framePath(path);
  if (publicRoute || frame || /^\/lgtm\.v1\.\w+\/\w+$/.test(path) ||
      /^\/github\/app\/(created|installed|authorized)$/.test(path)) {
    const headers = endToEnd(req.headers);
    for (const key of Object.keys(headers)) {
      if (key === 'forwarded' || key.startsWith('x-forwarded-') || frame && key === 'cookie') delete headers[key];
    }
    const forward = deadline => upstream(backend, res, req.url, { ...headers, ...forwarded }, req, deadline);
    const reply = await (authorize && !frame ? authorize({ path, headers, method: req.method }, forward) : forward());
    if (!reply) return res.writeHead(503, { 'cache-control': 'no-store' }).end();
    res.writeHead(reply.statusCode, endToEnd(reply.headers));
    res.flushHeaders();
    await pipeline(reply, res);
    return;
  }
  await serveInterface(root, path, req, res);
}

// Only the Studio website can upgrade the single authenticated voice route.
// Rebuild both handshakes to keep browser-supplied forwarding headers out.
async function voice(backend, authorize, url, req, browser, head) {
  const { host, origin } = url;
  const key = req.headers['sec-websocket-key'];
  if (req.method !== 'GET' || req.url !== voiceCall ||
      req.headersDistinct.host?.length !== 1 || req.headers.host !== host ||
      req.headers.origin !== origin || req.headers.upgrade?.toLowerCase() !== 'websocket' ||
      req.headers['sec-websocket-version'] !== '13' || !/^[a-z0-9+/]{22}==$/i.test(key) ||
      !req.headers.cookie || backend.signal.aborted || !backend.ready()) return browser.destroy();

  const forwarded = { host, 'x-forwarded-host': host, 'x-forwarded-proto': 'http' };
  const admission = await upstream(backend, browser, '/internal/website-access', forwarded);
  admission.resume();
  if (admission.statusCode !== 204 || browser.destroyed) return browser.destroy();

  const headers = { ...forwarded, origin, cookie: req.headers.cookie, connection: 'Upgrade',
    upgrade: 'websocket', 'sec-websocket-key': key, 'sec-websocket-version': '13' };
  const forward = () => {
    const { port, verify, signal } = backend;
    signal.throwIfAborted();
    const call = request({
      hostname: loopback, port, signal, path: req.url, headers,
      ...(verify ? { createConnection: verifiedConnection(port, verify, signal) } : { agent: false }),
    });
    call.once('error', () => browser.destroy());
    call.once('response', reply => { reply.destroy(); browser.destroy(); });
    call.once('upgrade', (reply, server, first) => {
      const accept = reply.headers['sec-websocket-accept'];
      if (browser.destroyed || signal.aborted || reply.statusCode !== 101 || !/^[a-z0-9+/]{27}=$/i.test(accept)) {
        server.destroy();
        return browser.destroy();
      }
      server.setTimeout(0);
      const stop = () => { server.destroy(); browser.destroy(); };
      signal.addEventListener('abort', stop, { once: true });
      browser.once('close', () => {
        signal.removeEventListener('abort', stop);
        server.destroy();
      });
      server.once('error', stop);
      server.once('close', () => browser.destroy());
      browser.write('HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ' + accept + '\r\n\r\n');
      if (first.length) browser.write(first);
      if (head.length) server.write(head);
      server.pipe(browser).pipe(server);
    });
    browser.once('close', () => call.destroy());
    call.setTimeout(10000, () => call.destroy());
    call.end();
    return true;
  };
  if (!(authorize ? await authorize({ path: req.url, method: req.method, headers }, forward) : forward())) browser.destroy();
}

async function listen(port, serverPort, handle, upgrade) {
  const server = createServer((req, res) => {
    isolateFrame(req, res);
    if (req.headersDistinct.host?.length !== 1 || req.headers.host !== host) return res.writeHead(421).end();
    // A request cannot nominate Origin, Cookie or other credentials for removal by the proxy.
    const options = req.headers.connection?.split(',') ?? [];
    if (options.some(item => !/^(close|keep-alive|te|upgrade)$/i.test(item.trim()))) return res.writeHead(400).end();
    const path = req.url.split('?', 1)[0];
    if (!path.startsWith('/') || path.startsWith('//')) return res.writeHead(400).end();
    req.on('error', () => res.destroy());
    handle(path, req, res).catch(() => {
      if (res.headersSent) res.destroy();
      else if (!res.destroyed) res.writeHead(502).end();
    });
  });
  const sockets = new Set();
  if (upgrade) server.on('upgrade', (req, socket, head) => {
    sockets.add(socket);
    socket.once('close', () => sockets.delete(socket));
    socket.once('error', () => socket.destroy());
    upgrade(url, req, socket, head).catch(() => socket.destroy());
  });
  server.listen(port, loopback);
  await once(server, 'listening');
  const url = new URL(`http://${loopback}:${/** @type {import('node:net').AddressInfo} */ (server.address()).port}`);
  const host = url.host;
  function close() {
    return new Promise(resolve => {
      server.close(() => resolve(undefined));
      server.closeAllConnections();
      for (const socket of sockets) socket.destroy();
    });
  }
  // Go may still be starting. Hold its port while the OS chooses a different ephemeral port.
  if (/** @type {import('node:net').AddressInfo} */ (server.address()).port === serverPort) {
    try { return await listen(0, serverPort, handle, upgrade); }
    finally { await close(); }
  }
  return { url, close };
}

/** Serves the packaged interface alone, for the window that asks which Studio to open. */
export async function serveChoice(root) {
  const { url, close } = await listen(0, 0, serveInterface.bind(null, root));
  return { url, close };
}

// Go fetches editor assets through its frame handler. Only the website forwards browser calls.
export async function startHosting({ resources, serverURL, webPort = 0, ready = () => true, verify, authorize }) {
  const target = new URL(serverURL);
  if (target.protocol !== 'http:' || target.hostname !== loopback || target.port === '0' ||
      target.href !== target.origin + '/') throw new Error('Expected a loopback Studio server origin.');
  if (!Number.isInteger(webPort) || webPort < 0 || webPort > 65535) throw new Error('Invalid website port.');
  const port = Number(target.port || 80);
  if (port === webPort) throw new Error('The website and server need separate ports.');
  const webRoot = await bundle(resources, 'web');
  const editorRoot = await bundle(resources, 'editor');
  const offline = new AbortController();
  const backend = { port, signal: offline.signal, ready, verify };
  const web = await listen(webPort, port, website.bind(null, webRoot, backend, authorize),
    voice.bind(null, backend, authorize));
  try {
    const editor = await listen(0, port, serveInterface.bind(null, editorRoot));
    let closing;
    return {
      url: web.url,
      editorURL: editor.url,
      disconnect: () => offline.abort(),
      close: () => closing ??= Promise.all([web.close(), editor.close()]),
    };
  } catch (error) {
    await web.close();
    throw error;
  }
}
