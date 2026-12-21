import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { once } from 'node:events';
import { createServer, request } from 'node:http';
import { connect } from 'node:net';
import { test } from 'node:test';
import { needsLoopback, openLoopback } from './loopback.mjs';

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
    socket.on('data', bytes => socket.write(bytes));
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
  const site = await server((_req, res) => res.end('reached'));
  t.after(() => site.close());
  const target = new URL(`http://localhost:${site.address().port}/`);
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
