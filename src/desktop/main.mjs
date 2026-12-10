// A fresh desktop starts a private local stack. A configured website opens in the same window
// and can be hosted on a different machine, including by the frontend development server.
//
// The window signs in with the server's password from a file, so the owner types no password. The
// sign-in runs in an isolated world of the window: the request carries the website's origin, so the
// server sets the cookie that the website uses, and the website's own code never sees the password.
//
// The settings come from environment variables, or from local.json beside this file:
//   LGTM_DESKTOP_URL            the website's address, such as https://studio.example:4179
//   LGTM_DESKTOP_CERTIFICATE    the SHA-256 fingerprint of the website's own certificate, as
//                               "sha256/<base64>"; the window trusts that certificate only
//   LGTM_DESKTOP_PASSWORD_FILE  a file that holds the server's password
import { app, BrowserWindow, dialog, session, shell } from 'electron';
import { installDebugShipping } from './debug-shipping.mjs';
import { localWebsite, startSingleNode } from './single-node.mjs';
import { existsSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));

/** The settings: the environment first, then local.json. */
function readSettings() {
  const file = join(here, 'local.json');
  const local = existsSync(file) ? JSON.parse(readFileSync(file, 'utf8')) : {};
  const url = process.env.LGTM_DESKTOP_URL || local.url;
  const data = join(app.getPath('userData'), 'single-node');
  return {
    data, singleNode: !url, url: new URL(url || localWebsite + '/#/harnesses'),
    certificate: process.env.LGTM_DESKTOP_CERTIFICATE || local.certificate || '',
    passwordFile: url ? process.env.LGTM_DESKTOP_PASSWORD_FILE || local.passwordFile || '' : join(data, 'website.password'),
  };
}

const settings = readSettings();
installDebugShipping({ app, BrowserWindow, session, settings });
const origin = settings.url.origin;

/** True for an address of the website itself. */
const ownAddress = (address) => {
  try { return new URL(address).origin === origin; } catch { return false; }
};

/** The address of a link that leaves the website opens in the owner's browser, when it is a web address. */
function openOutside(address) {
  try {
    const target = new URL(address);
    if (target.protocol === 'https:' || target.protocol === 'http:') void shell.openExternal(target.href);
  } catch { /* An address that does not parse opens nowhere. */ }
}

/**
 * The window trusts the website's own certificate by its fingerprint, and only for the website's host.
 * Every other certificate gets Chromium's own verification.
 */
function trustOwnCertificate(ses, verifyLocal) {
  ses.setCertificateVerifyProc((request, callback) => {
    if (verifyLocal && request.hostname === settings.url.hostname) {
      void verifyLocal(request.certificate).then(ok => callback(ok ? 0 : -2), () => callback(-2));
      return;
    }
    const own = request.hostname === settings.url.hostname && settings.certificate !== ''
      && request.certificate.fingerprint === settings.certificate;
    callback(own ? 0 : -3);
  });
}

/** The window may write to the clipboard of the website's copy buttons, and nothing else. */
function limitPermissions(ses) {
  ses.setPermissionRequestHandler((contents, permission, callback) => {
    callback(ownAddress(contents.getURL()) && permission === 'clipboard-sanitized-write');
  });
}

/** The world that the sign-in runs in. The website's code runs in world 0 and cannot read this one. */
const SIGN_IN_WORLD = 1001;

/**
 * Signs the window in with the password file, when the server has no session for it yet. It returns
 * what happened, for the terminal.
 */
async function signIn(contents) {
  if (!ownAddress(contents.getURL())) return 'waiting for the Studio website';
  if (!settings.passwordFile) return 'no password file is set, so the website asks for the password';
  let password;
  try { password = readFileSync(settings.passwordFile, 'utf8').trim(); } catch { return 'the password file could not be read'; }
  if (!password) return 'the password file is empty';
  const code = `(async () => {
    const call = (method, body) => fetch('/lgtm.v1.SessionService/' + method, {
      method: 'POST', credentials: 'include',
      headers: { 'content-type': 'application/json', 'connect-protocol-version': '1' },
      body: JSON.stringify(body),
    }).then((r) => r.json());
    const server = await call('GetServer', {});
    if (server.signedIn) return 'already signed in';
    const reply = await call('SignIn', { password: ${JSON.stringify(password)} });
    return reply.result === 'SIGN_IN_RESULT_SIGNED_IN' ? 'signed in' : 'the server refused the password';
  })()`;
  try {
    return await contents.executeJavaScriptInIsolatedWorld(SIGN_IN_WORLD, [{ code }]);
  } catch {
    return 'the sign-in did not reach the server';
  }
}

function createWindow() {
  const win = new BrowserWindow({
    width: 1440, height: 900, title: 'LGTM Studio', show: false,
    webPreferences: { contextIsolation: true, sandbox: true, nodeIntegration: false },
  });
  const contents = win.webContents;
  // A link to another site opens in the browser, and the window stays on the website.
  contents.setWindowOpenHandler(({ url }) => {
    if (ownAddress(url)) return { action: 'allow' };
    openOutside(url);
    return { action: 'deny' };
  });
  contents.on('will-navigate', (event, url) => {
    if (ownAddress(url)) return;
    event.preventDefault();
    openOutside(url);
  });
  // Every load checks the session, because a restart of the server ends it. A load that signs in reloads once, so
  // the website starts with its session; a second sign-in in a row is not attempted, so a refused password cannot loop.
  let justSignedIn = false;
  contents.on('did-finish-load', async () => {
    if (justSignedIn) { justSignedIn = false; return; }
    const outcome = await signIn(contents);
    if (outcome !== 'already signed in') console.log(`LGTM Studio desktop: ${outcome}.`);
    if (outcome === 'signed in') { justSignedIn = true; contents.reload(); }
  });
  contents.on('did-fail-load', (_event, code, description, address) => {
    console.log(`LGTM Studio desktop: ${address} did not load (${code} ${description}).`);
  });
  win.once('ready-to-show', () => win.show());
  void win.loadURL(settings.url.href);
}

const stopping = new AbortController();
app.on('before-quit', () => stopping.abort());
if (settings.singleNode && !app.requestSingleInstanceLock()) app.quit();
else app.whenReady().then(async () => {
  // In development the Vite server renames its prepared modules when its settings change, and a cached copy of the
  // old ones leaves the window blank. The app starts with an empty cache; the session cookie is kept.
  await session.defaultSession.clearCache();
  let verifyLocal;
  let loading;
  if (settings.singleNode) {
    loading = new BrowserWindow({ title: 'LGTM Studio', width: 540, height: 210,
      webPreferences: { sandbox: true, nodeIntegration: false, contextIsolation: true } });
    await loading.loadURL('data:text/html;charset=utf-8,' + encodeURIComponent('<title>LGTM Studio</title><main style="font:16px system-ui;padding:24px"><h2>Starting LGTM Studio</h2><p id="status" role="status">Preparing local services…</p></main>'));
    loading.on('closed', () => { if (!verifyLocal) app.quit(); });
    verifyLocal = await startSingleNode(here, settings.data, stopping.signal, () => {
      if (!stopping.signal.aborted) dialog.showErrorBox('LGTM Studio', 'The local client stopped. Reopen Studio to reconnect it.');
    }, process.env, status => {
      if (!loading.isDestroyed()) {
        void loading.webContents.executeJavaScript(
          `document.getElementById('status').textContent = ${JSON.stringify(status)}`
        ).catch(() => {});
      }
    });
  }
  trustOwnCertificate(session.defaultSession, verifyLocal);
  limitPermissions(session.defaultSession);
  createWindow();
  loading?.close();
  app.on('activate', () => { if (BrowserWindow.getAllWindows().length === 0) createWindow(); });
}).catch(error => {
  if (!stopping.signal.aborted) dialog.showErrorBox('LGTM Studio', error.message);
  app.quit();
});

app.on('window-all-closed', () => { if (process.platform !== 'darwin') app.quit(); });
