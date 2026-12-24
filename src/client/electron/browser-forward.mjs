import { randomBytes, randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { createServer, validateHeaderValue } from 'node:http';

const rpc = '/lgtm.v1.BrowserForwardService/ReadBrowserPage';
const unavailable = () => new Error('The remote runner could not verify the development page.');

// The guest never handles a Studio header, the lease, or the relay grant.
// Its HTTP origin lives only for this tab. A separate random host prevents
// the guest's cookie being sent to unrelated services on other localhost ports.
export async function forwardBrowser({ win, guestSession, agentId, url, connected, signal }) {
  if (!connected) return { url, managed: false };
  const source = new URL(url);
  if (!['127.0.0.1', 'localhost'].includes(source.hostname) || !['http:', 'https:'].includes(source.protocol) ||
      source.username || source.password || Number(source.port) < 1024 || !agentId || !guestSession ||
      guestSession === win.webContents.session || signal.aborted) throw unavailable();

  const deadline = AbortSignal.timeout(5800);
  const shutdown = new AbortController();
  const session = win.webContents.session;
  const endpoint = new URL(rpc, win.webContents.getURL());
  if (!['http:', 'https:'].includes(endpoint.protocol)) throw unavailable();
  const cookie = randomBytes(32).toString('hex');
  const name = 'lgtm-page-' + randomUUID();
  const host = randomUUID() + '.localhost';
  let origin, authority, grant, initial, pending = 0;
  const read = async (target, timeout) => {
    if (win.webContents.isDestroyed() || new URL(win.webContents.getURL()).origin !== endpoint.origin ||
        session !== win.webContents.session) throw unavailable();
    const response = await session.fetch(endpoint.href, {
      method: 'POST', redirect: 'error', credentials: 'include', cache: 'no-store',
      signal: AbortSignal.any([signal, shutdown.signal, timeout]),
      headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' },
      body: JSON.stringify({ agentId, url, grant, target }),
    });
    if (!response.ok || !response.body) throw unavailable();
    const chunks = [];
    let bytes = 0;
    for await (const chunk of response.body) {
      bytes += chunk.byteLength;
      if (bytes > 12 * 1024 * 1024) throw unavailable();
      chunks.push(chunk);
    }
    const result = JSON.parse(Buffer.concat(chunks).toString('utf8'));
    if (!Number.isInteger(result.status) || result.status < 200 || result.status > 599 ||
        typeof result.grant !== 'string' || !result.grant || (grant && result.grant !== grant)) throw unavailable();
    const responseHeaders = { 'Cache-Control': 'no-store', 'Referrer-Policy': 'no-referrer',
      'Content-Type': result.contentType || 'application/octet-stream', 'X-Content-Type-Options': 'nosniff',
      'Cross-Origin-Resource-Policy': 'same-origin', 'X-Frame-Options': 'DENY' };
    validateHeaderValue('Content-Type', responseHeaders['Content-Type']);
    if (result.location) {
      if (!validPath(result.location)) throw unavailable();
      responseHeaders.Location = result.location;
    }
    grant = result.grant;
    return { status: result.status, responseHeaders, content: Buffer.from(result.body ?? '', 'base64') };
  };

  const server = createServer({ maxHeaderSize: 16384, headersTimeout: 5000, requestTimeout: 5000 }, async (req, res) => {
    const fail = (code) => res.writeHead(code, { 'Cache-Control': 'no-store', Connection: 'close' }).end();
    if (!grant || !authority || req.headers.host !== authority ||
        !req.headers.cookie?.split(/;\s*/).includes(name + '=' + cookie) ||
        (req.headers.origin && req.headers.origin !== origin) ||
        req.headers['service-worker'] || !['GET', 'HEAD'].includes(req.method) ||
        req.headers['transfer-encoding'] || Number(req.headers['content-length'] ?? 0) !== 0 ||
        !validPath(req.url)) return fail(403);
    if (pending >= 8) return fail(503);
    pending++;
    try {
      let page;
      if (initial && req.url === source.pathname + source.search) {
        page = initial;
        initial = undefined;
      } else page = await read(req.url, AbortSignal.timeout(5500));
      res.writeHead(page.status, page.responseHeaders).end(req.method === 'HEAD' ? undefined : page.content);
    } catch {
      if (!res.headersSent) fail(502);
    } finally { pending--; }
  });
  server.maxConnections = 32;
  const close = () => {
    if (shutdown.signal.aborted) return;
    shutdown.abort();
    signal.removeEventListener('abort', close);
    server.close();
    server.closeAllConnections();
    initial = undefined;
    if (origin) void guestSession.cookies.remove(origin, name).catch(() => {});
  };
  signal.addEventListener('abort', close, { once: true });
  try {
    initial = await read(undefined, deadline);
    if (shutdown.signal.aborted || deadline.aborted) throw unavailable();
    server.listen(0, '127.0.0.1');
    await once(server, 'listening', { signal: AbortSignal.any([signal, deadline]) });
    authority = host + ':' + /** @type {import('node:net').AddressInfo} */ (server.address()).port;
    origin = 'http://' + authority;
    await guestSession.cookies.set({ url: origin, name, value: cookie, httpOnly: true, sameSite: 'strict', path: '/' });
    if (shutdown.signal.aborted || deadline.aborted) {
      void guestSession.cookies.remove(origin, name).catch(() => {});
      throw unavailable();
    }
    return { url: origin + source.pathname + source.search + source.hash, managed: true, close };
  } catch {
    close();
    throw unavailable();
  }
}

function validPath(value) {
  return typeof value === 'string' && value.length <= 8192 && value.startsWith('/') &&
    !value.startsWith('//') && !/[\\#\u0000-\u001f]/.test(value);
}
