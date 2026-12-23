// Run from a repository checkout with the desktop dependencies installed.
import { PRODUCT, WEB_CONTRACT } from './contract.mjs';
import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { networkInterfaces, tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { _electron } from '@playwright/test';
import executablePath from 'electron';

async function start(t, serve, debug, address = '127.0.0.1') {
  const profile = mkdtempSync(join(tmpdir(), 'studio-launch-'));
  const passwordFile = join(profile, 'password');
  writeFileSync(passwordFile, 'test-only', { mode: 0o600 });
  const server = createServer(serve);
  await new Promise((resolve) => server.listen(0, address, resolve));
  const url = `http://${address}:${server.address().port}`;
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
    },
  });
  const launch = await desktop.firstWindow({ timeout: 8000 });
  await launch.waitForURL('**/launch/index.html*', { timeout: 4000 });
  launch.setDefaultTimeout(6000);
  return { launch, desktop, url };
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
  if (!address) return t.skip('this computer has no network address besides loopback');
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
