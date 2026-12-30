// Run from a repository checkout with the desktop dependencies installed.
import { PRODUCT, WEB_CONTRACT } from './contract.mjs';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { X509Certificate } from 'node:crypto';
import { mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { createServer as createSecureServer } from 'node:https';
import { networkInterfaces, tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { _electron } from '@playwright/test';
import executablePath from 'electron';
import { fingerprint } from './loopback.mjs';

async function start(t, serve, debug, address = '127.0.0.1', packaged, editor) {
  const profile = mkdtempSync(join(tmpdir(), 'studio-launch-'));
  const passwordFile = join(profile, 'password');
  writeFileSync(passwordFile, 'test-only', { mode: 0o600 });
  let server = createServer(serve), env = {};
  if (packaged) {
    // A server over HTTPS with its own certificate, and an interface that only the desktop holds.
    const [key, cert] = ['key.pem', 'cert.pem'].map((name) => join(profile, name));
    execFileSync('openssl', ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes', '-days', '1',
      '-subj', '/CN=localhost', '-addext', 'subjectAltName=DNS:localhost', '-keyout', key, '-out', cert], { stdio: 'ignore' });
    mkdirSync(join(profile, 'resources/web'), { recursive: true });
    writeFileSync(join(profile, 'resources/web/index.html'), packaged);
    if (editor) {
      mkdirSync(join(profile, 'resources/editor'));
      writeFileSync(join(profile, 'resources/editor/index.html'), editor);
    }
    server = createSecureServer({ key: readFileSync(key), cert: readFileSync(cert) }, serve);
    env = { LGTM_DESKTOP_RESOURCES: join(profile, 'resources'), LGTM_DESKTOP_CERTIFICATE: fingerprint(new X509Certificate(readFileSync(cert))) };
  }
  await new Promise((resolve) => server.listen(0, address, resolve));
  const url = `${packaged ? 'https://localhost' : 'http://' + address}:${server.address().port}`;
  let desktop;
  t.after(async () => {
    await desktop?.close();
    server.close();
    rmSync(profile, { recursive: true, force: true });
  });
  desktop = await _electron.launch({
    executablePath,
    args: [
      ...(process.platform === 'linux' && !process.env.DISPLAY
        ? ['--ozone-platform=headless', '--screen-info={1600x1000}', '--disable-gpu']
        : []),
      '--user-data-dir=' + profile,
      import.meta.dirname,
    ],
    env: {
      ...process.env,
      LGTM_DESKTOP_URL: url,
      LGTM_DESKTOP_DEBUG: String(debug),
      LGTM_DESKTOP_PASSWORD_FILE: passwordFile,
      ...env,
    },
  });
  const launch = await desktop.firstWindow({ timeout: 8000 });
  await launch.waitForURL('**/launch/index.html*', { timeout: 4000 });
  launch.setDefaultTimeout(6000);
  return { launch, desktop, url, web: join(profile, 'resources/web') };
}

test('the launch window stays up through sign-in and hands off once after reload', async (t) => {
  let loads = 0;
  const signIn = Promise.withResolvers();
  const { launch, desktop } = await start(
    t,
    (req, res) => {
      if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT }));
      if (req.url.endsWith('/SignIn'))
        return signIn.promise.then(() => res.end('{"result":"SIGN_IN_RESULT_SIGNED_IN"}'));
      if (req.url === '/') loads++;
      res.setHeader('content-type', 'text/html');
      res.end('<main id="app"><h1>Visit ' + loads + '</h1></main>');
    },
    true,
  );
  assert.deepEqual(await launch.evaluate(() => [innerWidth, innerHeight]), [576, 360]);
  await launch.getByText('debug true').waitFor();
  await launch.getByText('Checking session').waitFor();
  await launch.waitForFunction(() => getComputedStyle(document.querySelector('.name')).opacity === '1');
  assert.equal(await launch.evaluate(() => document.fonts.check('650 48px Inter')), true);
  const visible = () =>
    desktop.evaluate(({ BrowserWindow }) =>
      BrowserWindow.getAllWindows()
        .filter((w) => w.isVisible())
        .map((w) => w.webContents.getURL()),
    );
  assert.deepEqual(await visible(), [launch.url()]);
  const closed = launch.waitForEvent('close');
  signIn.resolve();
  await closed;
  assert.equal(loads, 2);
  const [site] = desktop.windows();
  assert.deepEqual(await visible(), [site.url()]);
  assert.equal(await site.locator('h1').innerText(), 'Visit 2');
  assert.equal(await site.evaluate(() => typeof window.launch), 'undefined');
});

test('a failed load hands off to the retry page of the Studio window', async (t) => {
  let offline = true;
  const { launch, desktop } = await start(
    t,
    (req, res) => {
      if (offline) return res.destroy();
      if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, signedIn: true }));
      res.setHeader('content-type', 'text/html');
      res.end('<main id="app"><h1>Studio</h1></main>');
    },
    false,
  );
  assert.equal(await launch.getByText('debug true').isVisible(), false);
  const closed = launch.waitForEvent('close', { timeout: 10000 });
  await closed;
  const [site] = desktop.windows();
  await site.getByText('Studio could not reach the website').waitFor();
  offline = false;
  await site.getByRole('button', { name: 'Try again' }).click();
  await site.locator('h1', { hasText: 'Studio' }).waitFor();
});

test('an answer without a website shows the retry page, and Reload tries again', async (t) => {
  let status = 502;
  const { launch, desktop } = await start(t, (req, res) => {
    if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, signedIn: true }));
    if (!status) return res.destroy();
    res.writeHead(status, { 'content-type': 'text/html' }).end(status === 200 ? '<main id="app"><h1>Studio</h1></main>' : '');
  }, false);
  await launch.waitForEvent('close', { timeout: 10000 });
  const [site] = desktop.windows();
  await site.getByText('Studio could not reach the website').waitFor();
  const reload = () => desktop.evaluate(({ BrowserWindow, Menu }) => {
    // The menu command acts on the focused window, and a window without a screen has no focus.
    const view = Menu.getApplicationMenu().items.find((item) => item.role === 'viewmenu');
    if (!view.submenu.items.some((item) => item.role === 'reload' && item.accelerator === 'CmdOrCtrl+R')) throw new Error('no Reload');
    BrowserWindow.getAllWindows()[0].webContents.reload();
  });
  await reload();
  await site.getByText('Studio could not reach the website').waitFor();
  status = 200;
  await reload();
  await site.locator('h1', { hasText: 'Studio' }).waitFor();
  // The server is gone when the owner reloads a working window.
  status = 0;
  await reload();
  await site.getByText('Studio could not reach the website').waitFor();
  status = 200;
  await site.getByRole('button', { name: 'Try again' }).click();
  await site.locator('h1', { hasText: 'Studio' }).waitFor();
});

// The page of the website arrives, and the script that fills it does not. A missing part that the
// script itself imports has the same result.
for (const absent of ['/assets/index.js', '/assets/app.js']) {
  test(`a website without its script ${absent} shows the retry page`, async (t) => {
    let missing = absent;
    const { launch, desktop } = await start(t, (req, res) => {
      if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, signedIn: true }));
      if (req.url === missing) return res.writeHead(404).end();
      res.setHeader('content-type', req.url.endsWith('.js') ? 'text/javascript' : 'text/html');
      res.end({
        '/assets/index.js': "await import('./app.js');",
        '/assets/app.js': "document.getElementById('app').innerHTML = '<h1>Studio</h1>';",
      }[req.url] ?? '<div id="app"></div><script type="module" src="/assets/index.js"></script>');
    }, false);
    await launch.waitForEvent('close', { timeout: 10000 });
    const [site] = desktop.windows();
    await site.getByText('Studio could not reach the website').waitFor();
    missing = '';
    await site.getByRole('button', { name: 'Try again' }).click();
    await site.locator('h1', { hasText: 'Studio' }).waitFor();
    missing = absent;
    await desktop.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].webContents.reload());
    await site.getByText('Studio could not reach the website').waitFor();
  });
}

test('a window whose packaged interface disappears says so and offers a restart', async (t) => {
  const { launch, desktop, web } = await start(t, (req, res) => {
    if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, signedIn: true }));
    res.writeHead(404).end();
  }, false, '127.0.0.1', '<!doctype html><title>Studio</title><main id="app"><h1>Packaged Studio</h1></main>');
  await launch.waitForEvent('close', { timeout: 10000 });
  const [site] = desktop.windows();
  await site.locator('h1', { hasText: 'Packaged Studio' }).waitFor();
  const reload = () => desktop.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].webContents.reload());

  // Presses the page's button and returns what the app then asked of the system. The page stays, because
  // the question about running work can also be cancelled.
  const press = async (name) => {
    await desktop.evaluate(({ app }) => {
      globalThis.quit = app.quit;
      globalThis.calls = [];
      app.relaunch = () => calls.push('relaunch');
      app.quit = () => calls.push('quit');
    });
    try {
      await site.getByRole('button', { name }).click({ noWaitAfter: true });
      await site.waitForFunction((name) => document.querySelector('button')?.textContent === name, name);
    } finally {
      await desktop.evaluate(({ app }) => { app.quit = quit; });
    }
    return desktop.evaluate(() => calls);
  };

  renameSync(web, web + '-moved');
  await reload();
  await site.getByText('The files of LGTM Studio were replaced').waitFor();
  assert.deepEqual(await press('Restart Studio'), ['relaunch', 'quit']);

  // Without a program at the old place, a restart is not possible.
  await desktop.evaluate(() => { process.execPath += '-moved'; });
  await reload();
  await site.getByText('LGTM Studio was moved or removed').waitFor();
  assert.deepEqual(await press('Quit Studio'), ['quit']);

  renameSync(web + '-moved', web);
  await reload();
  await site.locator('h1', { hasText: 'Packaged Studio' }).waitFor();
});

test('reduced motion with an existing session waits for Studio to paint', async (t) => {
  const { launch, desktop } = await start(
    t,
    (req, res) => {
      if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, signedIn: true }));
      res.setHeader('content-type', 'text/html');
      res.end('<main id="app"></main>');
    },
    false,
  );
  await launch.emulateMedia({ reducedMotion: 'reduce' });
  await launch.waitForFunction(() => getComputedStyle(document.querySelector('.name')).opacity === '1');
  await launch.getByText('Opening workspace').waitFor();
  const site = desktop.windows().find((w) => w !== launch);
  assert.ok(site);
  const closed = launch.waitForEvent('close');
  await site.evaluate(() => {
    document.getElementById('app').innerHTML = '<h1>Studio</h1>';
  });
  await closed;
  assert.deepEqual(
    desktop.windows().map((w) => w.url()),
    [site.url()],
  );
});

test('a fast connection waits for the mark before showing Ready', async (t) => {
  const { launch } = await start(t, (req, res) => {
    if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, signedIn: true }));
    res.setHeader('content-type', 'text/html');
    res.end('<main id="app"><h1>Studio</h1></main>');
  }, false);
  await launch.getByText('Ready', { exact: true }).waitFor();
  assert.equal(await launch.locator('.name').evaluate((name) => getComputedStyle(name).opacity), '1');
});

for (const [name, server] of Object.entries({
  'another contract revision': { product: PRODUCT, contract: WEB_CONTRACT + 1 },
  'another product': { product: 'unrelated', contract: WEB_CONTRACT },
  'no product name': { contract: WEB_CONTRACT },
})) {
  test(`a website with ${name} never receives the password`, async (t) => {
    const seen = [];
    const { launch } = await start(t, (req, res) => {
      seen.push(req.url);
      if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify(server));
      res.setHeader('content-type', 'text/html');
      res.end('<main id="app"><h1>Studio</h1></main>');
    }, false);
    await launch.waitForEvent('close', { timeout: 10000 });
    assert.ok(seen.some((path) => path.endsWith('/GetServer')));
    assert.ok(!seen.some((path) => path.endsWith('/SignIn')));
  });
}

test('a configured website at a plain HTTP network address opens from a loopback address', async (t) => {
  const address = Object.values(networkInterfaces()).flat().find((a) => a.family === 'IPv4' && !a.internal)?.address;
  assert.ok(address, 'The loopback test needs a non-loopback IPv4 address.');
  const seen = [];
  const { launch, desktop, url } = await start(t, (req, res) => {
    seen.push([req.url, req.headers.host, req.headers.origin]);
    if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT }));
    if (req.url.endsWith('/SignIn')) return res.end('{"result":"SIGN_IN_RESULT_SIGNED_IN"}');
    res.setHeader('content-type', 'text/html');
    res.end('<main id="app"><h1>Studio</h1></main>');
  }, false, address);
  await launch.waitForEvent('close', { timeout: 10000 });
  const [site] = desktop.windows();
  await site.locator('h1', { hasText: 'Studio' }).waitFor();
  const server = new URL(url);
  assert.equal(new URL(site.url()).hostname, '127.0.0.1');
  assert.notEqual(new URL(site.url()).port, server.port);
  // The loopback page has a microphone to ask for, and it still names the server.
  assert.deepEqual(await site.evaluate(() => [isSecureContext, typeof navigator.mediaDevices?.getUserMedia, window.studioServer?.host]),
    [true, 'function', server.host]);
  // The password file signed the window in through the loopback address, and the server saw its own address.
  const signIn = seen.find(([path]) => path.endsWith('/SignIn'));
  assert.deepEqual(signIn?.slice(1), [server.host, server.origin]);
  assert.equal(seen.every(([, host]) => host === server.host), true);
});

test('the packaged interface signs in to a secure server that serves no website', async (t) => {
  const seen = [];
  const { launch, desktop, url } = await start(t, (req, res) => {
    seen.push([req.url, req.headers.host, req.headers.origin]);
    if (req.url.endsWith('/GetServer')) {
      return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, signedIn: /__Host-lgtm_session=s/.test(req.headers.cookie ?? '') }));
    }
    if (req.url.endsWith('/SignIn')) {
      return res.writeHead(200, { 'set-cookie': '__Host-lgtm_session=s; Path=/; HttpOnly; Secure; SameSite=Strict' }).end('{"result":"SIGN_IN_RESULT_SIGNED_IN"}');
    }
    res.writeHead(404).end();
  }, false, '127.0.0.1', '<!doctype html><title>Studio</title><main id="app"><h1>Packaged Studio</h1></main>');
  await launch.waitForEvent('close', { timeout: 10000 });
  const [site] = desktop.windows();
  await site.locator('h1', { hasText: 'Packaged Studio' }).waitFor();
  const server = new URL(url);
  assert.equal(new URL(site.url()).hostname, '127.0.0.1');
  assert.equal(await site.evaluate(() => window.studioServer?.host), server.host);
  assert.equal(await site.evaluate(() => fetch('/lgtm.v1.SessionService/GetServer', { method: 'POST' }).then((r) => r.json()).then((r) => r.signedIn)), true);
  // Only calls of the service reached the server, each with the server's own address.
  assert.equal(seen.every(([path]) => path.startsWith('/lgtm.v1.')), true, JSON.stringify(seen));
  assert.deepEqual(seen.find(([path]) => path.endsWith('/SignIn')).slice(1), [server.host, server.origin]);
});

test('a GitHub App is created in a window of its own and its answer reaches the server signed in', async (t) => {
  const github = [], callbacks = [];
  const outside = createServer((req, res) => {
    let body = '';
    req.on('data', (chunk) => { body += chunk; }).on('end', () => {
      github.push([req.method, req.url, body, req.headers.cookie]);
      // GitHub returns to the server's public address, which is not the address of the window.
      res.setHeader('content-type', 'text/html');
      res.end(`<title>Spoofed</title><a href="https://studio.invalid/github/app/created?code=c&state=s">Create</a>`);
    });
  });
  await new Promise((resolve) => outside.listen(0, '127.0.0.1', resolve));
  t.after(() => outside.close());
  const { launch, desktop } = await start(t, (req, res) => {
    if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT }));
    if (req.url.endsWith('/SignIn')) {
      return res.writeHead(200, { 'set-cookie': '__Host-lgtm_session=s; Path=/; HttpOnly; Secure; SameSite=Strict' }).end('{"result":"SIGN_IN_RESULT_SIGNED_IN"}');
    }
    if (req.url.startsWith('/github/app/')) {
      callbacks.push([req.url, req.headers.cookie]);
      return res.writeHead(303, { location: '/#/settings?section=connections&github_app_error=none' }).end();
    }
    res.writeHead(404).end();
  }, false, '127.0.0.1', `<!doctype html><title>Studio</title><main id="app"><h1>Studio</h1></main>
    <form method="post" target="studio-github" action="http://127.0.0.1:${outside.address().port}/settings/apps/new?state=s">
    <input type="hidden" name="manifest" value="the manifest"></form>`);
  await launch.waitForEvent('close', { timeout: 10000 });
  const [site] = desktop.windows();
  const origin = new URL(site.url()).origin;
  const opened = desktop.waitForEvent('window');
  await site.evaluate(() => document.querySelector('form').submit());
  const window = await opened;
  await window.getByText('Create').waitFor();
  assert.deepEqual(github, [['POST', '/settings/apps/new?state=s', 'manifest=the+manifest', undefined]]);
  assert.deepEqual(await window.evaluate(() => Object.keys(globalThis).filter((key) => key.startsWith('studio'))), []);
  const titles = await desktop.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().map((w) => w.getTitle()));
  assert.ok(titles.includes(`http://127.0.0.1:${outside.address().port}`), titles.join());

  const closed = window.waitForEvent('close');
  await window.getByText('Create').click({ noWaitAfter: true });
  await closed;
  await site.waitForURL(origin + '/#/settings?section=connections&github_app_error=none');
  await site.locator('h1', { hasText: 'Studio' }).waitFor();
  assert.deepEqual(callbacks, [['/github/app/created?code=c&state=s', '__Host-lgtm_session=s']]);
  assert.equal(desktop.windows().length, 1);
});

test('the packaged desktop gives a relayed frame its own origin and no Studio bridge or session', async t => {
  const key = 'p'.repeat(52), path = '/frames/' + key + '/';
  const sandbox = 'sandbox allow-scripts allow-popups allow-forms';
  const seen = [];
  const { launch, desktop } = await start(t, (req, res) => {
    if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, signedIn: true }));
    if (!req.url.startsWith(path)) return res.writeHead(404).end();
    seen.push([req.url, req.headers['x-lgtm-frame'], req.headers.cookie, req.headers.authorization]);
    if (req.url === path + 'assets/app.js') {
      return res.writeHead(200, { 'content-type': 'text/javascript' }).end(`
        try { parent.document.title; } catch {
          if (!window.studioFrames && !window.studioDesktop && !window.studioBrowser && location.origin === self.origin) {
            document.body.textContent = 'Isolated product';
          }
        }
      `);
    }
    res.writeHead(200, { 'content-type': 'text/html', 'content-security-policy': sandbox + ', ' + sandbox,
      'x-lgtm-frame-policy': "script-src 'self'" }).end('<body><script src="/assets/app.js"></script>');
  }, false, '127.0.0.1', '<main id="app"><h1>Studio</h1></main>');
  await launch.waitForEvent('close', { timeout: 10000 });
  const [site] = desktop.windows();
  const url = await site.evaluate(async path => {
    document.cookie = 'lgtm_session=test; Path=/';
    const iframe = document.createElement('iframe');
    iframe.sandbox = 'allow-scripts allow-same-origin allow-popups allow-forms';
    iframe.src = await window.studioFrames.open(path);
    document.body.append(iframe);
    return iframe.src;
  }, path);
  await site.frameLocator('iframe').getByText('Isolated product').waitFor({ timeout: 6000 });
  assert.deepEqual(seen, [[path, key, undefined, undefined], [path + 'assets/app.js', key, undefined, undefined]]);
  await site.evaluate(url => window.studioFrames.close(url), url);
});

test('the packaged editor is a clipboard-enabled child, with no desktop bridge', async t => {
  const { launch, desktop } = await start(t, (req, res) => {
    if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({ product: PRODUCT, contract: WEB_CONTRACT, signedIn: true }));
    res.writeHead(404).end();
  }, false, '127.0.0.1', '<main id="app"><h1>Studio</h1></main>', '<button>Editor</button>');
  await launch.waitForEvent('close', { timeout: 10000 });
  const [site] = desktop.windows();
  await site.evaluate(async () => {
    const editor = document.createElement('iframe');
    editor.sandbox = 'allow-scripts allow-same-origin allow-downloads';
    editor.allow = 'clipboard-read; clipboard-write';
    editor.src = await window.studioFrames.open('/frames/' + 'd'.repeat(52) + '/', 'editor');
    document.body.append(editor);
  });
  const editor = site.frameLocator('iframe').getByText('Editor');
  await editor.click({ timeout: 6000 });
  const permissions = await editor.evaluate(async () => [
    typeof window.studioFrames,
    (await navigator.permissions.query({ name: 'clipboard-read' })).state,
    (await navigator.permissions.query({ name: 'clipboard-write' })).state,
  ]);
  assert.deepEqual(permissions, ['undefined', 'granted', 'granted']);
});
