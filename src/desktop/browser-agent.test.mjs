import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { chromeTabs, runChrome, runGuest } from './browser-agent.mjs';

const origin = 'https://example.test';
const blocked = url => new URL(url).hostname === 'studio.test';
const read = { action: 'read' };

async function listen(t, handler) {
  const server = createServer(handler);
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => { server.close(); server.closeAllConnections(); });
  return '127.0.0.1:' + server.address().port;
}

test('debugger accepts a literal loopback host and port only', async () => {
  for (const address of ['localhost:9222', '127.1:9222', '0.0.0.0:9222', '127.0.0.1:0', '127.0.0.1:65536',
    'http://127.0.0.1:9222@site.test', '[::1]:9222/json', 'https://127.0.0.1:9222', '127.0.0.1:9222#x']) {
    await assert.rejects(chromeTabs(address, blocked), /refused/);
    await assert.rejects(runChrome(address, 'abc', origin, blocked, read), /refused/);
  }
  await assert.rejects(chromeTabs('http://[::1]:9222', () => true), /refused/);
  await assert.rejects(runChrome('127.0.0.1:9222', '../browser', origin, blocked, read), /refused/);
});

test('discovery filters non-page and mismatched debugger endpoints and strips URL secrets', async t => {
  const address = await listen(t, (req, res) => {
    assert.equal(req.url, '/json/list');
    const tab = { type: 'page', title: 'Demo', id: 'abc', url: origin + '/page?private#private',
      webSocketDebuggerUrl: 'ws://' + address + '/devtools/page/abc' };
    const list = [tab, { ...tab, type: 'worker' }, { ...tab, id: 'other' },
      { ...tab, webSocketDebuggerUrl: 'ws://other.test/devtools/page/abc' },
      { ...tab, url: 'file:///tmp/page' }, { ...tab, url: 'http://name:pass@site.test' },
      { ...tab, url: 'https://studio.test/' }, { ...tab, url: 'http://' + address + '/' }];
    res.end(JSON.stringify(list));
  });
  assert.deepEqual(await chromeTabs('http://' + address + '/', blocked),
    [{ id: 'abc', title: 'Demo', url: origin + '/page' }]);
});

test('a debugger upgrade cannot redirect to another target', async t => {
  const paths = [];
  const address = await listen(t, (req, res) => {
    paths.push(req.url);
    res.writeHead(302, { location: '/devtools/page/other' }).end();
  });
  await assert.rejects(runChrome(address, 'abc', origin, blocked, read));
  assert.deepEqual(paths, ['/devtools/page/abc']);
});

test('discovery refuses redirects and excessive responses', async t => {
  let requests = 0;
  const address = await listen(t, (req, res) => {
    requests++;
    if (requests === 1) res.writeHead(302, { location: '/' }).end();
    else res.end(' '.repeat(1024 * 1024) + '[]');
  });
  await assert.rejects(chromeTabs(address, blocked));
  assert.equal(requests, 1);
  await assert.rejects(chromeTabs(address, blocked));
});

function guest(run) {
  return {
    getURL: () => origin + '/',
    isDestroyed: () => false,
    isLoadingMainFrame: () => false,
    executeJavaScriptInIsolatedWorld: run,
  };
}

test('an untrusted command cannot supply script, CSS tests, data URLs or another origin', async () => {
  let called = false;
  const wc = guest(async () => { called = true; });
  for (const action of [{ action: 'eval' }, { action: 'click', selector: 'body:has(input[value])' },
    { action: 'navigate', url: 'https://other.test/' }, { action: 'navigate', url: 'https://name:pass@example.test/' },
    { action: 'navigate', url: 'javascript:void(0)' }, { action: 'scroll', delta: -10001 },
    { action: 'fill', selector: 'body > :nth-child(1)', text: 'π'.repeat(4097) }]) {
    await assert.rejects(runGuest(wc, origin, blocked, action));
  }
  await assert.rejects(runGuest(wc, origin, () => true, read));
  await assert.rejects(runGuest(wc, 'https://other.test', blocked, read));
  await assert.rejects(runGuest(wc, origin, blocked, read, AbortSignal.abort()));
  assert.equal(called, false);
});

test('the isolated guest refuses a late result after revocation, navigation or an oversized reply', async () => {
  const controller = new AbortController();
  const wc = guest(async (world, [{ code }]) => {
    assert.ok(world > 0 && world !== 999);
    assert.ok(!code.includes('injected'));
    return 'ok';
  });
  assert.equal(await runGuest(wc, origin, blocked, { ...read, script: 'injected' }), 'ok');
  const pending = runGuest(guest(() => new Promise(() => {})), origin, blocked, read, controller.signal);
  controller.abort();
  await assert.rejects(pending);
  const moved = guest(async () => { moved.getURL = () => 'https://elsewhere.test'; return 'secret'; });
  await assert.rejects(runGuest(moved, origin, blocked, read));
  await assert.rejects(runGuest(guest(async () => 'π'.repeat(6145)), origin, blocked, read));
});

// Set LGTM_TEST_CHROME to a disposable Chromium or headless shell executable.
// Never reuse an existing profile, debugger address or external website.
test('Chromium applies the commands only to the selected page and omits private controls', {
  skip: !process.env.LGTM_TEST_CHROME, timeout: 20000,
}, async t => {
  const away = 'http://' + await listen(t, (_req, res) => res.end('Different site'));
  const site = 'http://' + await listen(t, (req, res) => {
    if (req.url === '/redirect') return res.writeHead(302, { location: away }).end();
    res.setHeader('Content-Type', 'text/html; charset=utf-8');
    res.end(`<!doctype html><body>
      <h1 id="heading">Welcome</h1>
      <button onclick="document.getElementById('heading').innerText='Clicked'">Try me</button>
      <input type="search" value="private" oninput="document.getElementById('heading').innerText=this.value">
      <form><input type="password"><input type="text"><button>private</button></form>
      <textarea>private</textarea><div contenteditable>private</div><p hidden>private</p>
      <a href="https://other.test">Away</a><input autocomplete="one-time-code">
      <p style="margin-top:1300px">Bottom</p>
      <script>
        document.title = 'Ready' + location.pathname;
        document.querySelector = () => { throw new Error('The page world must be isolated') };
      </script>
    </body>`);
  });
  const profile = await mkdtemp(join(tmpdir(), 'studio-test-'));
  const chrome = spawn(process.env.LGTM_TEST_CHROME, ['--headless', '--remote-debugging-port=0',
    '--user-data-dir=' + profile, '--disable-background-networking', '--no-first-run', site + '/?private#private']);
  const done = once(chrome, 'exit');
  t.after(async () => {
    chrome.kill();
    await done;
    await rm(profile, { recursive: true, force: true });
  });
  let address, log = '';
  for await (const chunk of chrome.stderr.iterator({ destroyOnReturn: false })) {
    log += chunk;
    address = /DevTools listening on ws:\/\/(127\.0\.0\.1:\d+)/.exec(log)?.[1];
    if (address) break;
  }
  assert.ok(address, log);
  chrome.stderr.resume();
  // Chrome can list a destination while the old document is still live.
  async function waitForTab(url) {
    for (let i = 0; i < 100; i++) {
      const tab = (await chromeTabs(address, blocked)).find(entry => entry.url === url);
      if (tab && (url.startsWith(away) || tab.title === 'Ready' + new URL(url).pathname)) return tab;
      await new Promise(resolve => setTimeout(resolve, 25));
    }
    assert.fail('The test page did not load.');
  }
  const tab = await waitForTab(site + '/');
  const run = action => runChrome(address, tab.id, site, blocked, action);
  const result = await run(read);
  assert.match(result, /Welcome/);
  assert.doesNotMatch(result, /private/);
  const controls = result.split('\n').filter(line => line.startsWith('{')).map(line => JSON.parse(line));
  assert.deepEqual(controls.map(c => c.tag), ['button', 'input', 'textarea']);
  await run(controls[0]);
  assert.match(await run(read), /Clicked/);
  await run({ ...controls[1], text: 'Test "string"' });
  assert.match(await run(read), /Test "string"/);
  await assert.rejects(run({ action: 'click', selector: 'body > :nth-child(8)' }));
  await assert.rejects(run({ action: 'fill', selector: 'body > :nth-child(4) > :nth-child(2)', text: 'bad' }));
  await assert.rejects(runChrome(address, tab.id, origin, blocked, read));
  await run({ action: 'scroll', delta: 1100 });
  assert.match(await run(read), /Bottom/);
  await run({ action: 'navigate', url: site + '/new' });
  assert.equal((await waitForTab(site + '/new')).id, tab.id);
  // A site's own redirect can move the tab, but cannot extend its grant.
  await run({ action: 'navigate', url: site + '/redirect' });
  assert.equal((await waitForTab(away + '/')).id, tab.id);
  await assert.rejects(run(read));
});
