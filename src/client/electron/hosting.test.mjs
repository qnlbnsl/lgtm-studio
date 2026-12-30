import assert from 'node:assert/strict';
import { once } from 'node:events';
import { mkdir, mkdtemp, rm, symlink, writeFile } from 'node:fs/promises';
import { createServer, request } from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { text } from 'node:stream/consumers';
import { test } from 'node:test';
import { packagedInterface, startHosting } from './hosting.mjs';
import { openLoopback } from './loopback.mjs';

const admission = '/internal/website-access';
const login = '/lgtm.v1.SessionService/SignIn';

async function fixture(t, handle = (_req, res) => res.writeHead(404).end(), options = {}) {
  const resources = await mkdtemp(join(tmpdir(), 'studio assets '));
  const checks = [];
  const server = createServer((req, res) => {
    if (req.url === admission) {
      checks.push(req.headers);
      return res.writeHead(server.disabled ? 503 : 204).end();
    }
    handle(req, res);
  });
  t.after(async () => {
    server.close();
    server.closeAllConnections();
    await rm(resources, { recursive: true, force: true });
  });
  for (const name of ['web', 'editor']) {
    await mkdir(join(resources, name, 'assets'), { recursive: true });
    await writeFile(join(resources, name, 'index.html'), name);
  }
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const serverURL = new URL(`http://127.0.0.1:${server.address().port}`);
  const hosts = await startHosting({ resources, serverURL, ...options });
  t.after(hosts.close);
  return { ...hosts, resources, serverURL, server, checks };
}

function open(url, path, { method = 'GET', headers, body } = {}) {
  return new Promise((resolve, reject) => {
    request(url, { path, headers, method, agent: false }, resolve).on('error', reject).end(body);
  });
}

async function read(...args) {
  const reply = await open(...args);
  return { status: reply.statusCode, headers: reply.headers, body: await text(reply) };
}

test('web and editor serve their own packaged assets on separate loopback ports', async t => {
  const { resources, url, editorURL, checks } = await fixture(t);
  assert.equal(url.hostname, '127.0.0.1');
  assert.equal(editorURL.hostname, url.hostname);
  assert.notEqual(url.port, editorURL.port);
  await writeFile(join(resources, 'web', 'assets', 'app.js'), 'app');
  await writeFile(join(resources, 'editor', 'assets', 'open pencil.wasm'), 'wasm');
  assert.equal((await read(url, '/?start')).body, 'web');
  const script = await read(url, '/assets/app.js?v=1');
  assert.equal(script.body, 'app');
  assert.match(script.headers['content-type'], /javascript/);
  assert.equal((await read(editorURL, '/')).body, 'editor');
  const head = await read(editorURL, '/assets/open%20pencil.wasm', { method: 'HEAD' });
  assert.equal(head.headers['content-type'], 'application/wasm');
  assert.equal(head.headers['content-length'], '4');
  assert.equal(head.body, '');
  assert.equal((await read(editorURL, '/assets/app.js')).status, 404);
  assert.equal((await read(editorURL, login, { method: 'POST' })).status, 405);
  assert.equal(checks.length, 2);
  assert.equal(checks[0]['x-forwarded-host'], url.host);
  assert.equal(checks[0]['x-forwarded-proto'], 'http');
});

test('unexpected hosts, paths outside a bundle, machine and admin requests never reach handlers', async t => {
  const { url, editorURL, resources, checks } = await fixture(t, () => assert.fail('unexpected upstream call'));
  for (const site of [url, editorURL]) {
    assert.equal((await read(site, '/', { headers: { host: 'unrelated.invalid' } })).status, 421);
    assert.equal((await read(site, '/', { headers: { connection: 'Origin' } })).status, 400);
    assert.equal((await read(site, '//unrelated.invalid/')).status, 400);
    assert.equal((await read(site, 'http://unrelated.invalid/')).status, 400);
  }
  assert.equal(checks.length, 0);
  await symlink(join(resources, 'editor'), join(resources, 'web', 'link'), 'junction');
  for (const path of ['/../editor/index.html', '/%2e%2e%5ceditor/index.html', '/%', '/link/index.html',
    '/internal/secret', admission, '/lgtm.link.v1.LinkService/Join', login + '/../../internal/secret']) {
    assert.equal((await read(url, path)).status, 404, path);
  }
});

test('a foreign Origin reaches the server unchanged for its admission decision', async t => {
  const origin = 'https://unrelated.invalid';
  const { url } = await fixture(t, (req, res) => {
    assert.equal(req.headers.origin, origin);
    res.writeHead(403).end();
  });
  assert.equal((await read(url, login, { method: 'POST', headers: { origin } })).status, 403);
});

test('website access gates browser requests while health and the installer remain available', async t => {
  const { url, server, checks } = await fixture(t, (req, res) => {
    if (req.url === '/install/lgtm-runner.sh') return res.end('installer');
    assert.equal(req.url, '/healthz');
    res.writeHead(204).end();
  });
  server.disabled = true;
  assert.equal((await read(url, '/')).status, 503);
  assert.equal((await read(url, login, { method: 'POST' })).status, 503);
  assert.equal((await read(url, '/healthz')).status, 204);
  assert.equal((await read(url, '/install/lgtm-runner.sh')).body, 'installer');
  assert.equal(checks.length, 2);
  server.close();
  assert.equal((await read(url, '/')).status, 502);
});

test('a recorded page is forwarded without credentials and never gains the origin of the website', async t => {
  const frame = '/frames/' + 'k'.repeat(52) + '/';
  let authorized = 0;
  const { url, server } = await fixture(t, (req, res) => {
    assert.equal(req.url, frame + 'style.css?v=1');
    assert.equal(req.headers.cookie, undefined);
    res.writeHead(200, { 'content-security-policy': "default-src 'none'; sandbox allow-scripts" }).end('page');
  }, { authorize: (_call, forward) => { authorized++; return forward(); } });
  const page = await read(url, frame + 'style.css?v=1', { headers: { cookie: 'lgtm_session=owner' } });
  assert.equal(page.body, 'page');
  assert.equal(page.headers['content-security-policy'], "default-src 'none'; sandbox allow-scripts");
  assert.equal(authorized, 0);
  for (const path of ['/frames/', '/frames/index.html', frame + '../../index.html']) {
    const refused = await read(url, path);
    assert.equal(refused.status, 404, path);
    assert.match(refused.headers['content-security-policy'], /^sandbox /, path);
  }
  server.disabled = true;
  const off = await read(url, frame);
  assert.equal(off.status, 503);
  assert.match(off.headers['content-security-policy'], /^sandbox /);
});

test('the browser proxy retains credentials, origin, status and separate cookies', async t => {
  const cookies = ['lgtm_session=fixture; HttpOnly; SameSite=Strict', 'previous=; Max-Age=0'];
  const { url, checks } = await fixture(t, async (req, res) => {
    assert.equal(req.url, login);
    assert.equal(req.method, 'POST');
    assert.equal(req.headers.host, url.host);
    assert.equal(req.headers.origin, url.origin);
    assert.equal(req.headers.cookie, 'previous=old');
    assert.equal(req.headers['lgtm-request-key'], 'key');
    assert.equal(req.headers['x-forwarded-host'], url.host);
    assert.equal(req.headers['x-forwarded-proto'], 'http');
    assert.equal(req.headers['x-forwarded-for'], undefined);
    assert.equal(await text(req), '{"fixture":true}');
    res.writeHead(201, { 'set-cookie': cookies, 'cache-control': 'no-store' }).end('ok');
  });
  const reply = await read(url, login, {
    method: 'POST', body: '{"fixture":true}',
    headers: {
      origin: url.origin, cookie: 'previous=old', 'lgtm-request-key': 'key',
      'x-forwarded-host': 'other.invalid', 'x-forwarded-proto': 'https', 'x-forwarded-for': 'other',
    },
  });
  assert.equal(reply.status, 201);
  assert.equal(reply.body, 'ok');
  assert.deepEqual(reply.headers['set-cookie'], cookies);
  assert.equal(reply.headers['cache-control'], 'no-store');
  assert.equal(checks[0].cookie, undefined);
});

test('GitHub callbacks retain their query and return to a route of the bundled app', async t => {
  const { url } = await fixture(t, (req, res) => {
    assert.equal(req.url, '/github/app/installed?state=a%2Bb');
    res.writeHead(303, { location: '/#/settings?section=connections&ok=1' }).end();
  });
  const callback = await read(url, '/github/app/installed?state=a%2Bb');
  assert.equal(callback.status, 303);
  assert.equal(callback.headers.location, '/#/settings?section=connections&ok=1');
});

test('an open stream delivers data immediately and ends on cancellation or shutdown', { timeout: 5000 }, async t => {
  let closed;
  const { url, editorURL, close } = await fixture(t, (_req, res) => {
    closed = once(res, 'close');
    res.writeHead(200, { 'content-type': 'application/connect+proto' });
    res.write('first');
  });
  for (const stop of [false, true]) {
    const reply = await open(url, '/lgtm.v1.StreamService/OpenStreams', { method: 'POST' });
    const [chunk] = await once(reply, 'data');
    assert.equal(chunk.toString(), 'first');
    if (stop) await Promise.all([close(), close()]);
    else reply.destroy();
    await closed;
  }
  for (const site of [url, editorURL]) await assert.rejects(read(site, '/'), { code: 'ECONNREFUSED' });
});

test('shutdown cancels an unfinished website admission check', { timeout: 5000 }, async t => {
  const { url, server, close } = await fixture(t);
  server.removeAllListeners('request');
  const checking = once(server, 'request');
  const response = assert.rejects(read(url, '/'), { code: 'ECONNRESET' });
  const [req, res] = await checking;
  assert.equal(req.url, admission);
  const closed = once(res, 'close');
  await close();
  await Promise.all([closed, response]);
});

test('startup validates the upstream, requested port and both sites before opening the website', async t => {
  const { resources, url, serverURL, close } = await fixture(t);
  const webPort = Number(url.port);
  for (const bad of ['https://127.0.0.1', 'http://example.invalid', 'http://user@127.0.0.1', 'http://127.0.0.1/path']) {
    await assert.rejects(startHosting({ resources, serverURL: bad }), /loopback/);
  }
  await assert.rejects(startHosting({ resources, serverURL, webPort: '0' }), /Invalid website port/);
  await assert.rejects(startHosting({ resources, serverURL, webPort: Number(serverURL.port) }), /separate ports/);
  await assert.rejects(startHosting({ resources, serverURL, webPort }), { code: 'EADDRINUSE' });
  await close();
  const again = await startHosting({ resources, serverURL: serverURL.origin, webPort });
  t.after(again.close);
  assert.equal(again.url.href, url.href);
  await rm(join(resources, 'editor', 'index.html'));
  await assert.rejects(startHosting({ resources, serverURL }), /editor.*index.html/);
});

test('the proxy rechecks the private server pipe after admission before writing a credential', { timeout: 5000 }, async t => {
  const fixtureHost = await fixture(t, () => assert.fail('unverified request reached the server'));
  const { server, serverURL, resources, checks } = fixtureHost;
  let opened = 0;
  let bytesOnSecondConnection = 0;
  server.on('connection', socket => {
    if (++opened === 2) socket.on('data', chunk => { bytesOnSecondConnection += chunk.length; });
  });
  let probes = 0;
  const host = await startHosting({ resources, serverURL, verify: async () => {
    if (++probes === 2) throw new Error('original server exited');
  } });
  t.after(host.close);
  const reply = await read(host.url, login, { method: 'POST', body: 'private_fixture', headers: { cookie: 'lgtm_session=private' } });
  assert.equal(reply.status, 502);
  assert.equal(checks.length, 1);
  assert.equal(probes, 2);
  assert.equal(opened, 2);
  assert.equal(bytesOnSecondConnection, 0);
});

test('disconnect aborts a pending admission and keeps the website bound offline', { timeout: 5000 }, async t => {
  const { server, url, disconnect } = await fixture(t);
  server.removeAllListeners('request');
  const checking = once(server, 'request');
  const response = read(url, login, { method: 'POST', headers: { cookie: 'lgtm_session=private' } });
  const [req, res] = await checking;
  assert.equal(req.url, admission);
  const closed = once(res, 'close');
  disconnect();
  await closed;
  assert.equal((await response).status, 502);
  assert.equal((await read(url, login)).status, 503);
  assert.equal((await read(url, '/healthz')).status, 503);
});

test('early website requests wait for native readiness without contacting an occupied server port', async t => {
  const { resources, serverURL, server } = await fixture(t);
  let child;
  let connections = 0;
  server.on('connection', () => { connections++; });
  const host = await startHosting({ resources, serverURL,
    ready: () => child?.ready, verify: () => child.verify() });
  t.after(host.close);
  for (const path of ['/healthz', login]) {
    assert.equal((await read(host.url, path)).status, 503);
  }
  assert.equal(connections, 0);
  child = { ready: true, verify: async () => {} };
  assert.equal((await read(host.url, '/')).status, 200);
  assert.equal(connections, 1);
});

test('a synchronous verification failure refuses the request and the next connection can succeed', async t => {
  const { resources, serverURL, checks } = await fixture(t);
  let fail = true;
  const host = await startHosting({ resources, serverURL, verify: () => {
    if (fail) throw new Error('private_fixture');
    return Promise.resolve();
  } });
  t.after(host.close);
  assert.equal((await read(host.url, '/')).status, 502);
  assert.equal(checks.length, 0);
  fail = false;
  assert.equal((await read(host.url, '/')).status, 200);
});

test('a clean close during verification settles a pending POST without waiting for the probe', { timeout: 5000 }, async t => {
  const { resources, serverURL, server } = await fixture(t, () => assert.fail('an unverified request was forwarded'));
  const probe = Promise.withResolvers();
  let connections = 0;
  server.on('connection', socket => {
    if (++connections === 2) socket.end();
  });
  let probes = 0;
  const host = await startHosting({ resources, serverURL, verify: async () => {
    if (++probes === 2) await probe.promise;
  } });
  t.after(host.close);
  const response = await read(host.url, login, { method: 'POST', body: 'private_fixture' });
  assert.equal(response.status, 502);
  assert.equal(probes, 2);
  probe.resolve();
  assert.equal((await read(host.url, '/')).status, 200);
});

test('a stalled pipe check ends on the connection deadline or Quit and never writes a POST', { timeout: 5000 }, async t => {
  const { resources, serverURL, server } = await fixture(t, () => assert.fail('a stalled probe sent credentials'));
  t.mock.timers.enable({ apis: ['setTimeout'] });
  for (const quit of [false, true]) {
    let opened = 0;
    const closed = Promise.withResolvers();
    const checking = Promise.withResolvers();
    const resume = Promise.withResolvers();
    const connected = socket => {
      if (++opened !== 2) return;
      socket.once('data', () => assert.fail('unverified socket received bytes'));
      socket.once('close', closed.resolve);
    };
    server.on('connection', connected);
    let checks = 0;
    const host = await startHosting({ resources, serverURL, verify: async () => {
      if (++checks === 2) {
        checking.resolve();
        await resume.promise;
      }
    } });
    t.after(host.close);
    const result = read(host.url, login, { method: 'POST', body: 'private_fixture' });
    await checking.promise;
    if (quit) {
      const refused = assert.rejects(result, { code: 'ECONNRESET' });
      await host.close();
      await refused;
    } else {
      t.mock.timers.tick(10001);
      assert.equal((await result).status, 502);
    }
    await closed.promise;
    resume.resolve();
    await host.close();
    server.off('connection', connected);
  }
});

test('a verified watch survives silence beyond the handshake deadline and stops on Quit', { timeout: 5000 }, async t => {
  let stream;
  const { resources, serverURL } = await fixture(t, (_req, res) => {
    stream = res;
    res.writeHead(200, { 'content-type': 'application/connect+proto' });
    res.write('first');
  });
  const host = await startHosting({ resources, serverURL, verify: async () => {} });
  t.after(host.close);
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const reply = await open(host.url, '/lgtm.v1.RunnerService/WatchRunners', { method: 'POST', body: 'watch' });
  assert.equal((await once(reply, 'data'))[0].toString(), 'first');
  t.mock.timers.tick(60000);
  stream.write('second');
  assert.equal((await once(reply, 'data'))[0].toString(), 'second');
  const closed = once(stream, 'close');
  await host.close();
  await closed;
});

test('voice upgrades require website admission, same origin and normal session authorization', async t => {
  const path = '/lgtm.v1.Voice/Call';
  const { url, editorURL, server } = await fixture(t, undefined, {
    authorize({ headers }, forward) {
      assert.equal(headers.cookie, 'lgtm_session=handle');
      headers.cookie = 'lgtm_session=swapped';
      return forward();
    },
  });
  let upgrades = 0;
  server.on('upgrade', (req, socket) => {
    upgrades++;
    assert.equal(req.url, path);
    assert.equal(req.headers.cookie, 'lgtm_session=swapped');
    assert.equal(req.headers.origin, url.origin);
    assert.equal(req.headers.host, url.host);
    assert.equal(req.headers['x-forwarded-host'], url.host);
    socket.write('HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n');
    socket.pipe(socket);
  });
  const upgrade = (origin, route = path) => new Promise(resolve => {
    const req = request(url, { path: route, headers: {
      origin, cookie: 'lgtm_session=handle', upgrade: 'websocket', connection: 'Upgrade',
      'sec-websocket-version': '13', 'sec-websocket-key': 'dGhlIHNhbXBsZSBub25jZQ==', 'x-forwarded-host': 'foreign.invalid',
    } });
    req.on('error', () => resolve(false));
    req.on('response', res => { res.resume(); resolve(false); });
    req.on('upgrade', (_res, socket) => {
      socket.write('data');
      socket.once('data', data => { socket.destroy(); resolve(data.toString()); });
    });
    req.end();
  });
  assert.equal(await upgrade(editorURL.origin), false);
  assert.equal(await upgrade(url.origin, '/other'), false);
  server.disabled = true;
  assert.equal(await upgrade(url.origin), false);
  server.disabled = false;
  assert.equal(await upgrade(url.origin), 'data');
  assert.equal(upgrades, 1);
});

test('Personal uses the same editor origin and forwards the drawing through its website', async t => {
  const key = 'p'.repeat(52);
  const path = '/frames/' + key + '/';
  const { resources, url, checks } = await fixture(t, (req, res) => {
    assert.equal(req.url, path + 'files/design.fig');
    assert.equal(req.headers['x-lgtm-frame'], key);
    assert.equal(req.headers.cookie, undefined);
    assert.equal(req.headers.origin, url.origin);
    res.end('saved');
  });
  const editorRoot = await packagedInterface(resources, true, 'editor');
  const bridge = openLoopback(url, { editorRoot });
  t.after(() => bridge.close());
  const { host, port, origin } = new URL((await bridge.openFrame(path, 'editor')).url);
  const local = 'http://127.0.0.1:' + port;
  assert.equal((await read(local, '/', { headers: { host } })).body, 'editor');
  assert.equal(checks.length, 0);
  const reply = await read(local, '/files/design.fig', { method: 'PUT', headers: { host, origin } });
  assert.equal(reply.body, 'saved');
  assert.equal(checks.length, 1);
});
