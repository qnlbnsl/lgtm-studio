import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { once } from 'node:events';
import { execFileSync } from 'node:child_process';
import { X509Certificate } from 'node:crypto';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer, request } from 'node:http';
import { createServer as createSecureServer } from 'node:https';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { connect } from 'node:net';
import { test } from 'node:test';
import { fingerprint, needsLoopback, openLoopback } from './loopback.mjs';

// The stand-in server listens on loopback under another name, so the forwarders'
// rewriting of Host, Origin and Referer is visible in what it receives.
async function server(handler) {
  const http = createServer(handler);
  http.listen(0, '127.0.0.1');
  await once(http, 'listening');
  return http;
}

function call(address, { method = 'GET', headers = {}, body } = {}) {
  return new Promise((resolve, reject) => {
    const url = new URL(address);
    const req = request({ host: url.hostname, port: url.port, path: url.pathname + url.search, method,
      headers: { host: url.host, ...headers }, agent: false }, res => {
      let text = '';
      res.setEncoding('utf8').on('data', chunk => { text += chunk; }).on('end', () => resolve({ status: res.statusCode, headers: res.headers, text }));
    });
    req.on('error', reject).end(body);
  });
}

test('only a plain HTTP network address needs a loopback address', () => {
  for (const address of ['http://192.0.2.9:8787/', 'http://studio.lan/', 'http://[fd00::9]:8787/']) {
    assert.equal(needsLoopback(new URL(address)), true, address);
  }
  for (const address of ['https://192.0.2.9:8787/', 'http://localhost:8787/', 'http://127.0.0.1:8787/', 'http://[::1]:8787/', 'http://studio.localhost/']) {
    assert.equal(needsLoopback(new URL(address)), false, address);
  }
});

test('the server sees its own address, and the page keeps its cookie and its redirects', async t => {
  const seen = [];
  const site = await server((req, res) => {
    let body = '';
    req.setEncoding('utf8').on('data', chunk => { body += chunk; }).on('end', () => {
      seen.push({ url: req.url, host: req.headers.host, origin: req.headers.origin, referer: req.headers.referer, cookie: req.headers.cookie, body });
      if (req.url === '/moved') return res.writeHead(302, { location: `http://localhost:${frames.address().port}/frame?key=k` }).end();
      res.writeHead(200, { 'set-cookie': ['lgtm_session=s; Path=/; HttpOnly; SameSite=Strict', 'other=o'], 'content-type': 'text/plain' }).end('answer');
    });
  });
  const frames = await server((req, res) => res.end('frame ' + req.headers.host));
  t.after(() => { site.close(); frames.close(); });
  const target = new URL(`http://localhost:${site.address().port}/`);
  const bridge = openLoopback(target);
  t.after(() => bridge.close());

  const page = await bridge.local(target.href + 'studio/?a=1');
  assert.match(page, /^http:\/\/127\.0\.0\.1:\d+\/studio\/\?a=1$/);
  const origin = new URL(page).origin;
  assert.notEqual(new URL(page).port, String(site.address().port));
  assert.equal(bridge.shown(origin), target.origin);
  assert.equal(await bridge.local('http://elsewhere.example/'), undefined);
  assert.equal(await bridge.local('https://localhost/'), undefined);

  const reply = await call(origin + '/lgtm.v1.SessionService/SignIn', { method: 'POST', body: '{"p":1}',
    headers: { origin, referer: origin + '/#/sign-in', cookie: 'lgtm_session=old', 'content-type': 'application/json' } });
  assert.equal(reply.status, 200);
  assert.equal(reply.text, 'answer');
  assert.deepEqual(reply.headers['set-cookie'], ['lgtm_session=s; Path=/; HttpOnly; SameSite=Strict', 'other=o']);
  assert.deepEqual(seen[0], { url: '/lgtm.v1.SessionService/SignIn', host: target.host, origin: target.origin,
    referer: target.origin + '/', cookie: 'lgtm_session=old', body: '{"p":1}' });

  // Another site's Origin reaches the server as it is, so the server can still refuse it.
  await call(origin + '/x', { headers: { origin: 'https://elsewhere.example' } });
  assert.equal(seen[1].origin, 'https://elsewhere.example');

  // A redirect to another port of the server stays on loopback, where that port has its own forwarder.
  const moved = await call(origin + '/moved');
  assert.equal(moved.status, 302);
  const frame = new URL(moved.headers.location);
  assert.equal(frame.hostname, '127.0.0.1');
  assert.equal(frame.pathname + frame.search, '/frame?key=k');
  assert.equal((await call(frame.href)).text, 'frame localhost:' + frames.address().port);
  assert.equal(await bridge.local(`http://localhost:${frames.address().port}/again`), frame.origin + '/again');
});

test('a forwarder answers only at its own loopback address', async t => {
  const site = await server((_req, res) => res.end('reached'));
  t.after(() => site.close());
  const bridge = openLoopback(new URL(`http://localhost:${site.address().port}/`));
  t.after(() => bridge.close());
  const origin = new URL(await bridge.local(`http://localhost:${site.address().port}/`)).origin;
  assert.equal((await call(origin + '/', { headers: { host: 'rebound.example' } })).status, 421);
  assert.equal((await call(origin + '/')).text, 'reached');
});

test('a WebSocket reaches the server with the server\'s own origin', async t => {
  let handshake;
  const site = await server();
  site.on('upgrade', (req, socket) => {
    handshake = req.headers;
    const accept = createHash('sha1').update(req.headers['sec-websocket-key'] + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
    socket.write(`HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`);
    socket.on('data', bytes => socket.write(bytes)).on('end', () => socket.end());
  });
  t.after(() => site.close());
  const target = new URL(`http://localhost:${site.address().port}/`);
  const bridge = openLoopback(target);
  const origin = new URL(await bridge.local(target.href)).origin;

  const socket = connect(new URL(origin).port, '127.0.0.1');
  await once(socket, 'connect');
  socket.write(`GET /lgtm.v1.Voice/Call HTTP/1.1\r\nHost: ${new URL(origin).host}\r\nOrigin: ${origin}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n`);
  let text = '';
  socket.setEncoding('latin1').on('data', chunk => { text += chunk; });
  await new Promise(resolve => { const wait = () => text.includes('\r\n\r\n') ? resolve() : setTimeout(wait, 5); wait(); });
  assert.match(text, /^HTTP\/1\.1 101 /);
  assert.match(text, /Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK\+xOo=/);
  assert.equal(handshake.host, target.host);
  assert.equal(handshake.origin, target.origin);
  assert.equal(handshake.upgrade, 'websocket');
  socket.write('audio');
  await new Promise(resolve => { const wait = () => text.endsWith('audio') ? resolve() : setTimeout(wait, 5); wait(); });

  // Closing the window's bridge ends the call's connection as well.
  const closed = once(socket, 'close');
  bridge.close();
  await closed;
  assert.equal(await bridge.local(target.href), undefined);
});

test('a stream reaches the page as it is written, and leaving it ends it at the server', async t => {
  let ended;
  const gone = new Promise(resolve => { ended = resolve; });
  const site = await server((req, res) => {
    res.writeHead(200, { 'content-type': 'application/connect+json' });
    res.write('first');
    req.socket.on('close', ended);
  });
  t.after(() => site.close());
  const target = new URL(`http://localhost:${site.address().port}/`);
  const bridge = openLoopback(target);
  t.after(() => bridge.close());
  const url = new URL(await bridge.local(target.href + 'watch'));
  const req = request({ host: url.hostname, port: url.port, path: url.pathname, headers: { host: url.host }, agent: false });
  req.end();
  const [res] = await once(req, 'response');
  const [chunk] = await once(res, 'data');
  assert.equal(String(chunk), 'first');
  req.destroy();
  await gone;
});

test('an unreachable server answers 502', async t => {
  const site = await server();
  const port = site.address().port;
  site.close();
  await once(site, 'close');
  const bridge = openLoopback(new URL(`http://localhost:${port}/`));
  t.after(() => bridge.close());
  assert.equal((await call(await bridge.local(`http://localhost:${port}/`))).status, 502);
});

test('a response the server drops ends for the page, so the website can reconnect', async t => {
  const site = await server((req, res) => {
    res.writeHead(200, { 'content-type': 'application/connect+json' });
    res.write('first', () => req.socket.destroy());
  });
  t.after(() => site.close());
  const target = new URL(`http://localhost:${site.address().port}/`);
  const bridge = openLoopback(target);
  t.after(() => bridge.close());
  const url = new URL(await bridge.local(target.href + 'watch'));
  const req = request({ host: url.hostname, port: url.port, path: url.pathname, headers: { host: url.host }, agent: false });
  req.end();
  const [res] = await once(req, 'response');
  const dropped = new Promise(resolve => res.on('close', () => resolve(res.complete)));
  res.resume();
  assert.equal(await Promise.race([dropped, new Promise(resolve => setTimeout(() => resolve('still open'), 2000))]), false);
});

test('the response head reaches the page before the first message of a stream', async t => {
  const site = await server((_req, res) => {
    res.writeHead(200, { 'content-type': 'application/connect+json', connection: 'close' });
    res.flushHeaders();
  });
  t.after(() => { site.close(); site.closeAllConnections(); });
  const target = new URL(`http://localhost:${site.address().port}/`);
  const bridge = openLoopback(target);
  t.after(() => bridge.close());
  const url = new URL(await bridge.local(target.href + 'watch'));
  const req = request({ host: url.hostname, port: url.port, path: url.pathname, headers: { host: url.host, connection: 'keep-alive' }, agent: false });
  req.end();
  const res = await Promise.race([once(req, 'response').then(([answer]) => answer), new Promise(resolve => setTimeout(resolve, 2000))]);
  assert.ok(res, 'the page received the response head');
  // The page's own connection stays open for its next call, whatever the server's connection does.
  assert.equal(res.headers.connection, 'keep-alive');
  req.destroy();
});

test('a server keeps its loopback port across launches when the port is free', async t => {
  // Another program can hold the port that belongs to a server, so take a server whose port is free.
  let site, target, free = false;
  while (!free) {
    const candidate = site = await server((_req, res) => res.end('reached'));
    t.after(() => candidate.close());
    target = new URL(`http://localhost:${site.address().port}/`);
    const probe = createServer().listen(20000 + createHash('sha256').update(target.origin).digest().readUInt32BE(0) % 40000, '127.0.0.1');
    free = await once(probe, 'listening').then(() => true, () => false);
    if (free) await new Promise(done => probe.close(done));
  }
  const first = openLoopback(target);
  const page = await first.local(target.href);
  // A second window for the same server while the first is open takes another port.
  const second = openLoopback(target);
  const other = await second.local(target.href);
  assert.notEqual(other, page);
  assert.equal((await call(other)).text, 'reached');
  await Promise.all([first.close(), second.close()]);
  const again = openLoopback(target);
  t.after(() => again.close());
  assert.equal(await again.local(target.href), page);
  assert.notEqual(await again.local(`http://localhost:${site.address().port + 1}/`), page);
});

test('the packaged interface answers itself, and a secure server receives only its own routes', async t => {
  const work = mkdtempSync(join(tmpdir(), 'studio-loopback-'));
  t.after(() => rmSync(work, { recursive: true, force: true }));
  const key = join(work, 'key.pem'), cert = join(work, 'cert.pem'), root = join(work, 'web');
  execFileSync('openssl', ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes', '-days', '1',
    '-subj', '/CN=localhost', '-addext', 'subjectAltName=DNS:localhost', '-keyout', key, '-out', cert], { stdio: 'ignore' });
  mkdirSync(root);
  writeFileSync(join(root, 'index.html'), 'packaged interface');
  const seen = [];
  const site = createSecureServer({ key: readFileSync(key), cert: readFileSync(cert) }, (req, res) => {
    seen.push([req.url, req.headers.host, req.headers.origin]);
    if (req.url.endsWith('/app.js')) {
      return res.writeHead(200, { 'content-encoding': 'gzip', 'x-accepted': req.headers['accept-encoding'], 'cache-control': 'private, max-age=3600, immutable' }).end('packed');
    }
    res.writeHead(200, { 'set-cookie': '__Host-lgtm_session=s; Path=/; HttpOnly; Secure; SameSite=Strict' }).end('server');
  });
  let connections = 0;
  site.on('secureConnection', () => { connections++; });
  site.on('upgrade', (req, socket) => { seen.push([req.url, req.headers.host, req.headers.origin]); socket.end('HTTP/1.1 101 Switching Protocols\r\n\r\n'); });
  site.listen(0, '127.0.0.1');
  await once(site, 'listening');
  t.after(() => { site.close(); site.closeAllConnections(); });
  const target = new URL(`https://localhost:${site.address().port}/`);
  const pin = fingerprint(new X509Certificate(readFileSync(cert)));
  const bridge = openLoopback(target, { root, trust: certificate => fingerprint(certificate) === pin });
  t.after(() => bridge.close());
  const origin = new URL(await bridge.local(target.href)).origin;

  assert.equal((await call(origin + '/')).text, 'packaged interface');
  assert.equal((await call(origin + '/index.html')).text, 'packaged interface');
  for (const path of ['/missing.js', '/internal/website-access', '/lgtm.link.v1.LinkService/Open', '/install/a/../../internal/secret', '/%2e%2e/key.pem']) {
    assert.equal((await call(origin + path)).status, 404, path);
  }
  assert.deepEqual(seen, [], 'no interface path reaches the server');

  const reply = await call(origin + '/lgtm.v1.SessionService/SignIn', { method: 'POST', body: '{}', headers: { origin } });
  assert.equal(reply.text, 'server');
  assert.deepEqual(reply.headers['set-cookie'], ['__Host-lgtm_session=s; Path=/; HttpOnly; Secure; SameSite=Strict']);
  for (const path of ['/healthz', '/install/lgtm-runner.sh', '/install/' + 'a'.repeat(64) + '/lgtm-runner.sh', '/mcp', '/github/app/created?code=c']) {
    assert.equal((await call(origin + path)).text, 'server', path);
  }
  assert.deepEqual(seen[0], ['/lgtm.v1.SessionService/SignIn', target.host, target.origin]);
  // A recorded page is served below the website's own address, and never gains its origin.
  const frame = '/frames/' + 'k'.repeat(52) + '/';
  const page = await call(origin + frame + 'style.css');
  assert.equal(page.text, 'server');
  assert.match(page.headers['content-security-policy'], /^sandbox (?!.*allow-same-origin)/);
  // The browser and the server agree on the compression and on the cache. The forwarder only passes it on.
  const script = await call(origin + frame + 'app.js', { headers: { 'accept-encoding': 'gzip, br' } });
  assert.deepEqual([script.text, script.headers['content-encoding'], script.headers['x-accepted'], script.headers['cache-control']],
    ['packed', 'gzip', 'gzip, br', 'private, max-age=3600, immutable']);
  for (const path of ['/frames/', '/frames/short/', '/frames/index.html']) {
    const refused = await call(origin + path);
    assert.equal(refused.status, 404, path);
    assert.match(refused.headers['content-security-policy'], /^sandbox /, path);
  }
  // Preview frames of a secure server load at their own addresses.
  assert.equal(await bridge.local('https://localhost:1/frame'), undefined);

  const socket = connect(new URL(origin).port, '127.0.0.1');
  socket.write(`GET /lgtm.v1.Voice/Call HTTP/1.1\r\nHost: ${new URL(origin).host}\r\nOrigin: ${origin}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n`);
  assert.match(String((await once(socket, 'data'))[0]), /^HTTP\/1\.1 101 /);
  assert.deepEqual(seen.at(-1), ['/lgtm.v1.Voice/Call', target.host, target.origin]);

  // Calls share a verified connection instead of a handshake each.
  assert.ok(connections <= 2, connections + ' connections');

  // A certificate that nobody vouches for gets no request, and so no cookie and no password.
  const before = seen.length;
  for (const trust of [undefined, () => false, () => Promise.reject(Error('unreadable'))]) {
    const stranger = openLoopback(target, { root, trust });
    const page = new URL(await stranger.local(target.href)).origin;
    assert.equal((await call(page + '/')).text, 'packaged interface');
    assert.equal((await call(page + '/lgtm.v1.SessionService/SignIn', { method: 'POST', body: 'secret' })).status, 502);
    await stranger.close();
  }
  assert.equal(seen.length, before);
});

test('a server under a path receives its calls there while the interface stays at the root', async t => {
  const root = mkdtempSync(join(tmpdir(), 'studio-path-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  writeFileSync(join(root, 'index.html'), 'packaged interface');
  const seen = [];
  const site = await server((req, res) => { seen.push(req.url); res.end('server'); });
  site.on('upgrade', (req, socket) => { seen.push(req.url); socket.end('HTTP/1.1 101 Switching Protocols\r\n\r\n'); });
  t.after(() => site.close());
  const target = new URL(`http://localhost:${site.address().port}/lgtm/`);
  const bridge = openLoopback(target, { root });
  t.after(() => bridge.close());
  const page = await bridge.local(target.href);
  assert.equal(new URL(page).pathname, '/');
  assert.equal(await bridge.local(target.href + 'github/app/created?code=c'), page + 'github/app/created?code=c');
  assert.equal((await call(page)).text, 'packaged interface');
  assert.equal((await call(page + 'lgtm.v1.SessionService/GetServer', { method: 'POST' })).text, 'server');

  const upgrade = async path => {
    const socket = connect(new URL(page).port, '127.0.0.1');
    socket.on('error', () => {});
    socket.write(`GET ${path} HTTP/1.1\r\nHost: ${new URL(page).host}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n`);
    let text = '';
    socket.on('data', chunk => { text += chunk; });
    await once(socket, 'close');
    return text.slice(0, 12);
  };
  assert.equal(await upgrade('/lgtm.v1.Voice/Call'), 'HTTP/1.1 101');
  assert.equal(await upgrade('/internal/website-access'), '');
  assert.deepEqual(seen, ['/lgtm/lgtm.v1.SessionService/GetServer', '/lgtm/lgtm.v1.Voice/Call']);
});

test('a server at 127.0.0.1 is forwarded once', async t => {
  const bridge = openLoopback(new URL('http://127.0.0.1:8790/'));
  t.after(() => bridge.close());
  const page = await bridge.local('http://127.0.0.1:8790/');
  assert.notEqual(new URL(page).port, '8790');
  assert.equal(await bridge.local(page), undefined);
});

test('a frame belongs to one Studio document and only its main frame can replace or close it', async t => {
  const { EventEmitter } = await import('node:events');
  const bridge = openLoopback(new URL('https://localhost/lgtm/'));
  t.after(() => bridge.close());
  const host = new EventEmitter();
  const senderFrame = host.mainFrame = { url: 'http://127.0.0.1:8800/' };
  let invoke;
  host.ipc = { handle(name, fn) { assert.equal(name, 'studio:frame'); invoke = fn; } };
  bridge.attachFrames(host, url => url === senderFrame.url);
  const path = '/frames/' + 'r'.repeat(52) + '/';
  assert.equal(await invoke({ senderFrame: { ...senderFrame } }, 'open', path), undefined);
  for (const bad of ['/healthz', path + '..', path + '?q', path + '%2f', '//elsewhere', null]) {
    assert.equal(await invoke({ senderFrame }, 'open', bad), undefined);
  }
  const open = async () => new URL(await invoke({ senderFrame }, 'open', path));
  const check = url => call('http://127.0.0.1:' + url.port + '/');
  const editor = new URL(await invoke({ senderFrame }, 'open', path, 'editor'));
  const first = await open();
  assert.match(first.hostname, /^[a-f0-9-]+\.localhost$/);
  assert.equal((await check(first)).status, 421);
  const second = await open();
  await assert.rejects(check(first));
  await invoke({ senderFrame }, 'close', first.href);
  assert.equal((await check(second)).status, 421);
  await invoke({ senderFrame }, 'close', second.href);
  await assert.rejects(check(second));
  assert.equal((await check(editor)).status, 421);
  for (const event of ['did-navigate', 'render-process-gone', 'destroyed']) {
    const frame = await open();
    host.emit(event);
    await assert.rejects(check(editor));
    await assert.rejects(check(frame));
  }
  await bridge.close();
  assert.equal(await invoke({ senderFrame }, 'open', path), undefined);
});

test('the packaged editor serves its own assets and only relays files under the server path', async t => {
  const editorRoot = mkdtempSync(join(tmpdir(), 'studio-editor-'));
  t.after(() => rmSync(editorRoot, { recursive: true, force: true }));
  writeFileSync(join(editorRoot, 'index.html'), 'editor');
  writeFileSync(join(editorRoot, 'layout.wasm'), 'layout');
  const seen = [];
  const site = await server((req, res) => {
    seen.push([req.url, req.headers.origin, req.headers['x-lgtm-frame'], req.headers.cookie]);
    res.end('drawing');
  });
  t.after(() => site.close());
  const target = new URL(`http://127.0.0.1:${site.address().port}/studio/`);
  const bridge = openLoopback(target, { editorRoot });
  t.after(() => bridge.close());
  const key = 'd'.repeat(52), path = '/frames/' + key + '/';
  const frame = await bridge.openFrame(path, 'editor');
  const { host, origin, port } = new URL(frame.url);
  const get = (url, method = 'GET', headers = {}) =>
    call('http://127.0.0.1:' + port + url, { method, headers: { host, ...headers } });
  assert.equal(bridge.isEditor(origin), true);
  assert.equal((await get('/?file=test')).text, 'editor');
  assert.equal((await get('/layout.wasm')).headers['content-type'], 'application/wasm');
  assert.equal((await get('/missing')).status, 404);
  assert.equal((await get('/files/app.fig', 'PUT')).status, 421);
  assert.equal((await get('/files/app.fig', 'PUT', { origin: target.origin })).status, 421);
  const saved = await get('/files/app.fig', 'PUT', { origin, cookie: 'lgtm_session=test' });
  assert.equal(saved.text, 'drawing');
  assert.equal(saved.headers['content-security-policy'], 'sandbox');
  assert.deepEqual(seen, [['/studio' + path + 'files/app.fig', target.origin, key, undefined]]);
  frame.close();
  assert.equal(bridge.isEditor(origin), false);
  await assert.rejects(get('/'));
});

test('a development editor can relay assets without disclosing the editor query', async t => {
  const site = await server((req, res) => res.end(req.url));
  t.after(() => site.close());
  const bridge = openLoopback(new URL(`http://127.0.0.1:${site.address().port}/`));
  t.after(() => bridge.close());
  const path = '/frames/' + 'd'.repeat(52) + '/';
  const frame = await bridge.openFrame(path, 'editor');
  const { host, origin, port } = new URL(frame.url);
  assert.equal(bridge.isEditor(origin), false);
  const reply = await call('http://127.0.0.1:' + port + '/?lgtm_frame=test&file=local', { headers: { host } });
  assert.equal(reply.text, path);
});
