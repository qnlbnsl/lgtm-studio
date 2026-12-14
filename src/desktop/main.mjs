// Electron keeps one background owner of the configured services. Windows can
// be hidden, reopened or recreated without launching a second set of children.
import { app, BrowserWindow, WebContentsView, clipboard, dialog, Menu, MenuItem, nativeImage, safeStorage, session, shell, Tray } from 'electron';
import { attachBrowser, studioDestination } from './browser.mjs';
import { createBrowserAccess } from './browser-access.mjs';
import { chromeTabs, watchChrome, runChrome, runGuest } from './browser-agent.mjs';
import { debugPanel } from './debug-panel.mjs';
import { privateFile, startNative } from './native.mjs';
import { limitLocalCookie } from './local-sessions.mjs';
import { WorkerCancelled } from './windows-worker.mjs';
import { readSettings } from './settings.mjs';
import { startSingleNode } from './single-node.mjs';
import { installTray } from './tray.mjs';
import { describeWork, stopLocalWork } from './work.mjs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const stopping = new AbortController();
const access = createBrowserAccess({ dialog, chromeTabs, watchChrome, runChrome, runGuest });
let debug, settings, tray, primary, loading, service, ready = false;
let startup;

/** True for an address of the website itself. */
const ownAddress = (address) => {
  try { return new URL(address).origin === settings.url.origin; } catch { return false; }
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
    const own = request.hostname === settings.url.hostname && Boolean(settings.certificate)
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
  try { password = (await privateFile(settings.passwordFile, 4096, settings.resources)).toString('utf8').trim(); } catch { return 'the password file could not be read'; }
  if (!password) return 'the password file is empty';
  debug.registerSecret(password);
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

function createWindow(show) {
  const win = new BrowserWindow({
    width: 1440, height: 900, title: 'LGTM Studio', show: false,
    webPreferences: { contextIsolation: true, sandbox: true, nodeIntegration: false, devTools: false, preload: join(here, 'browser-preload.cjs') },
  });
  const blocked = studioDestination({ ...settings, editorURL: service?.editorURL });
  debug.attach(win);
  attachBrowser(win, { WebContentsView, session, clipboard, access }, ownAddress, blocked);
  win.webContents.on('did-create-window', child => {
    debug.attach(child);
    attachBrowser(child, { WebContentsView, session, clipboard, access }, ownAddress, blocked);
    child.webContents.setWindowOpenHandler(() => ({ action: 'deny' }));
  });
  primary = win;
  tray.track(win);
  const contents = win.webContents;
  // A link to another site opens in the browser, and the window stays on the website.
  contents.setWindowOpenHandler(({ url }) => {
    if (ownAddress(url)) return { action: 'allow' };
    openOutside(url);
    return { action: 'deny' };
  });
  contents.on('will-navigate', (event, url) => {
    if (url === 'about:blank#retry' && contents.getURL().startsWith('data:')) {
      event.preventDefault();
      loadStudio(win);
      return;
    }
    if (ownAddress(url)) return;
    event.preventDefault();
    openOutside(url);
  });
  // Every load checks the session, because a restart of the server ends it. A load that signs in reloads once, so
  // the website starts with its session; a second sign-in in a row is not attempted, so a refused password cannot loop.
  let justSignedIn = false;
  contents.on('did-finish-load', async () => {
    if (settings.profile === 'local') return;
    if (justSignedIn) { justSignedIn = false; return; }
    const outcome = await signIn(contents);
    if (outcome !== 'already signed in') console.log(`LGTM Studio desktop: ${outcome}.`);
    if (outcome === 'signed in') { justSignedIn = true; contents.reload(); }
  });
  if (show) win.once('ready-to-show', () => win.show());
  loadStudio(win);
}

function loadStudio(win) {
  void win.loadURL(settings.url.href).catch(() => {
    if (win.isDestroyed() || stopping.signal.aborted) return;
    const offline = '<title>LGTM Studio</title><main style="font:16px system-ui;padding:24px">' +
      '<h2>Studio could not reach the website</h2><p>Check the server and your connection.</p>' +
      '<button onclick="location.href=\'about:blank#retry\'">Try again</button></main>';
    void win.loadURL('data:text/html;charset=utf-8,' + encodeURIComponent(offline)).catch(() => {});
  });
}

function open() {
  const win = ready ? primary : loading;
  if (!win || win.isDestroyed()) {
    if (ready) createWindow(true);
    return;
  }
  if (win.isMinimized()) win.restore();
  win.show();
  win.focus();
  if (ready && win.webContents.getURL().startsWith('data:')) loadStudio(win);
}

// Only an explicit native menu choice can resume a signed-out local window.
async function signInLocal() {
  if (!ready || stopping.signal.aborted) return;
  try {
    const changed = await service.signIn();
    if (stopping.signal.aborted) return;
    if (changed && primary && !primary.isDestroyed()) loadStudio(primary);
    open();
  } catch {
    if (!stopping.signal.aborted) dialog.showErrorBox('LGTM Studio', 'Studio could not sign in. Check the local server and try again.');
  }
}

function progress(status) {
  if (loading && !loading.isDestroyed()) {
    void loading.webContents.executeJavaScript(
      `document.getElementById('status').textContent = ${JSON.stringify(status)}`
    ).catch(() => {});
  }
}

function onExit(message) {
  if (!stopping.signal.aborted) dialog.showErrorBox('LGTM Studio', message + ' Quit and restart Studio to reconnect.');
}

function work() {
  return {
    role: settings.profile === 'compose' ? 'client' : service?.role ?? settings.role,
    workerId: service?.workerId,
    clientDir: settings.clientDir,
    fetch: settings.profile === 'local' ? service.fetch : ((path, init) => session.defaultSession.fetch(new URL(path, settings.url).href,
      { ...init, credentials: 'include', redirect: 'error' })),
  };
}

async function stop() {
  // A confirmation during startup cancels enrollment and waits for rollback.
  if (!ready) stopping.abort();
  await startup.catch(() => {});
  if (ready) {
    try { await stopLocalWork(work()); }
    catch { dialog.showErrorBox('LGTM Studio', 'Studio could not verify every interruption. Check the work status when you reconnect.'); }
  }
  stopping.abort();
  await service?.stop();
}

async function start() {
  const ses = session.defaultSession;
  tray = installTray({ app, Tray, Menu, MenuItem, nativeImage, dialog, role: settings.role, profile: settings.profile,
    signIn: signInLocal,
    open, describeWork: () => ready ? describeWork(work()) : 'Studio is still starting.', stop });
  // Do not present a machine certificate to a site in a guest session.
  app.on('select-client-certificate', (event, contents, _url, _list, answer) => {
    if (contents?.session === session.defaultSession) return;
    event.preventDefault();
    answer();
  });
  // A renderer with unsaved changes must not leave a half-stopped desktop after confirmation.
  app.on('web-contents-created', (_event, contents) => {
    contents.on('will-prevent-unload', event => { if (stopping.signal.aborted) event.preventDefault(); });
  });
  await ses.clearCache();
  if (settings.profile === 'local') limitLocalCookie(ses.webRequest, settings.url);
  let verifyLocal;
  if (settings.role !== 'viewer') {
    loading = new BrowserWindow({ title: 'LGTM Studio', width: 540, height: 210,
      webPreferences: { sandbox: true, nodeIntegration: false, contextIsolation: true } });
    tray.track(loading);
    await loading.loadURL('data:text/html;charset=utf-8,' + encodeURIComponent('<title>LGTM Studio</title><main style="font:16px system-ui;padding:24px"><h2>Starting LGTM Studio</h2><p id="status" role="status">Preparing local services…</p></main>'));
    stopping.signal.throwIfAborted();
    if (settings.profile === 'compose') {
      verifyLocal = await startSingleNode(here, settings.data, stopping.signal, onExit, process.env, progress);
    } else {
      service = await startNative({ diagnostic: debug.service, registerSecret: debug.registerSecret, settings, safeStorage, cookies: ses.cookies, progress, signal: stopping.signal,
        promptWorker: options => dialog.showMessageBox(options), onExit, setRole: tray.setRole });
    }
  }
  stopping.signal.throwIfAborted();
  trustOwnCertificate(ses, verifyLocal);
  limitPermissions(ses);
  ready = true;
  createWindow(!loading || loading.isVisible());
  loading?.destroy();
}

async function launch() {
  if (!app.requestSingleInstanceLock()) return app.exit(0);
  try {
    settings = readSettings({ here, userData: app.getPath('userData'), resources: process.resourcesPath, packaged: app.isPackaged });
    debug = debugPanel({ app, BrowserWindow, session, settings, dialog, ownAddress });
    await app.whenReady();
    startup = start();
    await startup;
  } catch (error) {
    if (stopping.signal.aborted) return;
    stopping.abort();
    await service?.stop().catch(() => {});
    if (error instanceof WorkerCancelled) return app.exit(0);
    dialog.showErrorBox('LGTM Studio', error.message);
    app.exit(1);
  }
}

void launch();
