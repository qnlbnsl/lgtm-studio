import { once } from 'node:events';
import { createServer, request } from 'node:http';
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { forwardBrowser } from './browser-forward.mjs';

const agentId = 'lead';
const url = 'https://127.0.0.1:4179/screen?view=one#result';

test('an open receives a checked page and serves only that isolated tab until the lease ends', async (t) => {
  const calls = [];
  const server = createServer(async (req, res) => {
    let data = '';
    for await (const part of req) data += part;
    const body = JSON.parse(data);
    calls.push({ path: req.url, body, cookie: req.headers.cookie });
    if (body.target === '/revoked') return res.writeHead(403).end();
    res.writeHead(200, { 'Content-Type': 'application/json', 'Set-Cookie': 'private=studio' });
    res.end(JSON.stringify({ grant: 'native-only', contentType: 'text/html', status: 200,
      body: Buffer.from(body.target ?? 'first').toString('base64') }));
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  const win = { webContents: {
    getURL: () => 'http://127.0.0.1:' + server.address().port + '/#/studio',
    session: { fetch }, isDestroyed: () => false,
  } };
  const aborter = new AbortController();
  let auth, removed;
  const guestSession = { cookies: {
    set: async (cookie) => { auth = cookie; },
    remove: async (origin, name) => { removed = [origin, name]; },
  } };
  const relay = await forwardBrowser({ win, guestSession, agentId, url, signal: aborter.signal, connected: true });
  t.after(relay.close);
  const tab = new URL(relay.url);
  assert.ok(relay.managed && tab.hostname.endsWith('.localhost'));
  assert.equal(tab.hash, '#result');
  assert.equal(auth.url, tab.origin);
  assert.ok(auth.httpOnly && auth.sameSite === 'strict');
  const get = (path, extra = {}, method = 'GET') =>
    new Promise((resolve, reject) => {
      const call = request({ host: '127.0.0.1', port: tab.port, path, method, headers: {
        host: tab.host, cookie: auth.name + '=' + auth.value, ...extra,
      } }, async (response) => {
        let body = '';
        for await (const chunk of response) body += chunk;
        resolve(new Response(body, { status: response.statusCode, headers: response.headers }));
      });
      call.on('error', reject);
      call.end();
    });
  assert.equal((await get('/', { host: 'other' })).status, 403);
  assert.equal((await get('/', { cookie: '' })).status, 403);
  assert.equal((await get('/', { origin: 'http://other' })).status, 403);
  assert.equal((await get('/', {}, 'POST')).status, 403);
  const first = await get('/screen?view=one');
  assert.equal(await first.text(), 'first');
  assert.equal(first.headers.get('set-cookie'), null);
  assert.deepEqual(calls, [{ path: '/lgtm.v1.BrowserForwardService/ReadBrowserPage', body: { agentId, url }, cookie: undefined }]);
  assert.equal(await (await get('/asset.js')).text(), '/asset.js');
  assert.deepEqual(calls[1].body, { agentId, url, grant: 'native-only', target: '/asset.js' });
  assert.equal((await get('/revoked')).status, 502);
  aborter.abort();
  assert.deepEqual(removed, [tab.origin, auth.name]);
  await assert.rejects(get('/asset.js'));
});

test('a remote forward cannot fall back to a laptop address or use the Studio partition', async () => {
  const signal = new AbortController().signal;
  const session = { fetch: async () => new Response('', { status: 403 }) };
  const win = { webContents: { session, getURL: () => 'https://studio.invalid/', isDestroyed: () => false } };
  const args = { agentId, signal, win, connected: true, guestSession: {}, url };
  await assert.rejects(forwardBrowser(args));
  await assert.rejects(forwardBrowser({ ...args, guestSession: session }));
  for (const bad of ['https://example.org/', 'http://localhost/', 'http://127.0.0.1:80/', 'http://user@localhost:4179/']) {
    await assert.rejects(forwardBrowser({ ...args, url: bad }));
  }
  assert.deepEqual(await forwardBrowser({ ...args, connected: false }), { url, managed: false });
});
