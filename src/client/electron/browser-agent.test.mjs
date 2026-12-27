import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { access, constants, mkdtemp, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { chromium } from '@playwright/test';
import { chromeTabs, runChrome, runGuest, watchChrome } from './browser-agent.mjs';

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
    { action: 'click', selector: 'body > :nth-child(1)' },
    { action: 'fill', selector: 'ref:' + '1'.repeat(32), text: 'π'.repeat(4097) }]) {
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

// Never reuse an existing profile, debugger address or external website.
test('Chromium applies the commands only to the selected page and omits private controls', {
  timeout: 20000,
}, async t => {
  const away = 'http://' + await listen(t, (_req, res) => res.end('Different site'));
  // The test server can change the live page between an observation and a click.
  const edits = [];
  const edit = () => {
    const started = Promise.withResolvers(), finished = Promise.withResolvers();
    edits.push({ started, finished });
    return async () => {
      (await started.promise).end();
      await finished.promise;
    };
  };
  const site = 'http://' + await listen(t, (req, res) => {
    if (req.url === '/wait') { edits[0].started.resolve(res); return; }
    if (req.url === '/done') { edits.shift().finished.resolve(); return res.end(); }
    if (req.url === '/redirect') return res.writeHead(302, { location: away }).end();
    res.setHeader('Content-Type', 'text/html; charset=utf-8');
    if (req.url === '/visibility') return res.end(`<!doctype html><body>
      <div style="overflow:hidden;line-height:20px;height:20px">First<br>Clipped</div>
      <div style="overflow:hidden;white-space:pre;line-height:20px;height:20px">Shown\nWrappedHidden</div>
      <div style="position:relative">
        <span>Obscured</span><button>ObscuredButton</button>
        <div style="position:absolute;inset:0;background:white">Loading</div>
      </div>
      <div style="overflow:hidden;height:10px"><br><button>BelowClip</button></div>
      <div style="position:fixed;top:-100px;left:0">Outside</div>
      <div style="position:relative">
        <span>UnderPaint</span><button>CoveredButton</button>
        <div style="position:absolute;inset:0;background:white;pointer-events:none"></div>
      </div>
      <span style="color:transparent">Transparent</span>
      <span style="-webkit-text-security:disc">Masked</span>
      <button>Accessible</button>
      <script>document.title = 'Ready' + location.pathname</script>
    </body>`);
    if (['/reorder', '/replace', '/relabel', '/refill'].includes(req.url)) return res.end(`<!doctype html><body>
      <button onclick="this.innerText='Clicked'">First</button>
      <button onclick="this.innerText='Clicked'">Second</button>
      <input type="text" oninput="document.querySelector('button').innerText='Filled'">
      <script>
        document.title = 'Ready' + location.pathname;
        fetch('/wait').then(() => {
          const first = document.querySelector('button');
          if (location.pathname === '/reorder') first.before(first.nextElementSibling);
          if (location.pathname === '/replace') first.replaceWith(first.cloneNode(true));
          if (location.pathname === '/relabel') first.innerText = 'New';
          if (location.pathname === '/refill') {
            const field = document.querySelector('input');
            field.replaceWith(field.cloneNode(true));
          }
          return fetch('/done');
        });
      </script>
    </body>`);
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
  const executable = chromium.executablePath();
  await access(executable, constants.X_OK);
  // The local runner's temporary path is too long for Chromium's Linux socket.
  const profile = await mkdtemp(join(process.platform === 'linux' ? '/tmp' : tmpdir(), 'studio-test-'));
  // This browser visits only the test's loopback servers. Ubuntu runners restrict user namespaces.
  const chrome = spawn(executable, ['--headless', '--window-size=1280,800', '--no-sandbox', '--remote-debugging-port=0',
    '--user-data-dir=' + profile, '--disable-background-networking', '--no-first-run', site + '/?private#private'],
    { env: { ...process.env, TMPDIR: profile } });
  const done = once(chrome, 'exit');
  t.after(async () => {
    chrome.kill();
    await done;
    // Chromium helpers can finish their last profile writes just after the parent exits.
    await rm(profile, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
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
  const share = new AbortController();
  const run = action => runChrome(address, tab.id, site, blocked, action, share.signal);
  const controlsOf = result => result.split('\n').filter(line => line.startsWith('{')).map(line => JSON.parse(line));
  const result = await run(read);
  assert.match(result, /Welcome/);
  assert.doesNotMatch(result, /private/);
  const controls = controlsOf(result);
  assert.ok(controls.every(c => /^ref:[0-9a-f]{32}$/.test(c.selector)));
  assert.deepEqual(controls.map(c => c.tag), ['button', 'input', 'textarea']);
  await run(controls[0]);
  await assert.rejects(run(controls[0]), 'a control cannot be used twice');
  const afterClick = await run(read);
  assert.match(afterClick, /Clicked/);
  await run({ ...controlsOf(afterClick)[1], text: 'Test "string"' });
  assert.match(await run(read), /Test "string"/);
  await assert.rejects(run({ action: 'click', selector: 'body > :nth-child(8)' }));
  await assert.rejects(run({ action: 'fill', selector: 'body > :nth-child(4) > :nth-child(2)', text: 'bad' }));
  await assert.rejects(runChrome(address, tab.id, origin, blocked, read));
  await run({ action: 'scroll', delta: 1100 });
  assert.match(await run(read), /Bottom/);
  await run({ action: 'navigate', url: site + '/new' });
  assert.equal((await waitForTab(site + '/new')).id, tab.id);
  await run({ action: 'navigate', url: site + '/visibility' });
  await waitForTab(site + '/visibility');
  const visible = await run(read);
  for (const label of ['First', 'Shown', 'Loading', 'Accessible']) assert.ok(visible.includes(label), visible);
  assert.doesNotMatch(visible, /Clipped|WrappedHidden|Obscured|BelowClip|Outside|UnderPaint|CoveredButton|Transparent|Masked/);
  assert.deepEqual(controlsOf(visible).map(c => c.tag), ['button']);

  // References are bound to the observation and approved share.
  const stale = controlsOf(visible)[0];
  await run(read);
  await assert.rejects(run(stale));
  const fresh = controlsOf(await run(read))[0];
  await assert.rejects(runChrome(address, tab.id, site, blocked, fresh, new AbortController().signal));

  for (const change of ['reorder', 'replace', 'relabel', 'refill']) {
    const apply = edit();
    await run({ action: 'navigate', url: site + '/' + change });
    await waitForTab(site + '/' + change);
    const seen = controlsOf(await run(read));
    assert.deepEqual(seen.map(c => c.action), ['click', 'click', 'fill']);
    const before = change === 'refill' ? { ...seen[2], text: 'example' } : seen[0];
    await apply();
    await assert.rejects(run(before), change);
    assert.doesNotMatch(await run(read), /Clicked|Filled/);
  }

  // The dedicated watcher keeps the grant through normal navigation and
  // revokes it on a cross-origin redirect without waiting for another poll.
  const watch = new AbortController();
  const revoked = Promise.withResolvers();
  let ended = false;
  t.after(() => watch.abort());
  await watchChrome(address, tab.id, site, blocked, watch.signal, () => {
    ended = true;
    revoked.resolve();
  });
  await run({ action: 'navigate', url: site + '/normal' });
  await waitForTab(site + '/normal');
  assert.match(await run(read), /Welcome/);
  assert.equal(ended, false);
  await run({ action: 'navigate', url: site + '/redirect' });
  assert.equal((await waitForTab(away + '/')).id, tab.id);
  await revoked.promise;
  await assert.rejects(run(read));
});
