import { limitPermissions } from './voice-permissions.mjs';
// Electron keeps one background owner of the configured services. Windows can
// be hidden, reopened or recreated without launching a second set of children.
import { app, BrowserWindow, WebContentsView, clipboard, dialog, Menu, MenuItem, nativeImage, net, powerMonitor, safeStorage, session, shell, systemPreferences, Tray } from 'electron';
import { attachBrowser, studioDestination } from './browser.mjs';
import { createBrowserAccess } from './browser-access.mjs';
import { chromeTabs, watchChrome, runChrome, runGuest } from './browser-agent.mjs';
import { debugPanel } from './debug-panel.mjs';
import { privateFile, startNative } from './native.mjs';
import { attachConnect } from './connect.mjs';
import { guardStudioNavigation } from './navigation.mjs';
import { limitLocalCookie } from './local-sessions.mjs';
import { packagedInterface } from './hosting.mjs';
import { fingerprint, needsLoopback, openLoopback } from './loopback.mjs';
import { WorkerCancelled } from './windows-worker.mjs';
import { readSettings } from './settings.mjs';
import { PRODUCT, WEB_CONTRACT } from './contract.mjs';
import { startSingleNode } from './single-node.mjs';
import { installTray } from './tray.mjs';
import { describeWork, stopLocalWork } from './work.mjs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const launchFolder = join(here, 'launch');
const icon = join(launchFolder, 'icon.png');
// LGTM_DESKTOP_DEBUG=true labels the startup step in the launch window.
const debugLabel = process.env.LGTM_DESKTOP_DEBUG === 'true';
const macMedia = process.platform === 'darwin' ? systemPreferences : undefined;
const stopping = new AbortController();
const access = createBrowserAccess({ dataDirectory: () => app.getPath('userData'), dialog, chromeTabs, watchChrome, runChrome, runGuest });
let debug, settings, tray, primary, loading, service, loopback, root, ready = false;
let startup, attachMicrophone, animated = Promise.resolve();

/** True for an address of the website itself. */
const ownAddress = (address) => {
  try { return new URL(address).origin === settings.url.origin; } catch { return false; }
};

/**
 * The window trusts the website's own certificate by its fingerprint, and only for the website's host.
 * Every other certificate gets Chromium's own verification.
 */
function trustOwnCertificate(ses, verifyLocal) {
  // The window may load from a loopback address. The certificate belongs to the server behind it.
  const { hostname } = settings.server ?? settings.url;
  ses.setCertificateVerifyProc((request, callback) => {
    if (verifyLocal && request.hostname === hostname) {
      void verifyLocal(request.certificate).then(ok => callback(ok ? 0 : -2), () => callback(-2));
      return;
    }
    const own = request.hostname === hostname && Boolean(settings.certificate)
      && request.certificate.fingerprint === settings.certificate;
    callback(own ? 0 : -3);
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
    if (server.product !== '${PRODUCT}') return 'the address does not answer as an LGTM Studio server, so the password was not sent';
    if (server.contract !== ${WEB_CONTRACT}) return 'the server speaks another contract revision, so the password was not sent';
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

/** Resolves true once the website has mounted and painted its first screen, or false if a navigation interrupted it. */
async function painted(contents) {
  try {
    return await contents.executeJavaScriptInIsolatedWorld(SIGN_IN_WORLD, [{ code: `
      new Promise(resolve => {
        function check() {
          if (!document.querySelector('#app > *')) requestAnimationFrame(check);
          else requestAnimationFrame(() => requestAnimationFrame(() => resolve(true)));
        }
        check();
      })` }]);
  } catch {
    return false;
  }
}

/**
 * Creates the Studio window. During startup the launch window stays in front until the animation has finished and the
 * website has painted, or until the website gives up and shows its own retry page.
 */
function createWindow(show, launch) {
  const win = new BrowserWindow({
    width: 1440, height: 900, title: 'LGTM Studio', show: false, icon,
    webPreferences: { contextIsolation: true, sandbox: true, nodeIntegration: false, devTools: false, preload: join(here, 'browser-preload.cjs'),
      // The page names the server it is connected to, not the loopback address it loaded from.
      additionalArguments: settings.profile === 'local' ? ['--studio-personal'] : settings.server ? ['--studio-server=' + settings.server.host] : [] },
  });
  const destination = studioDestination({ ...settings, editorURL: service?.editorURL });
  const blocked = url => destination(url) || !!loopback?.owns(url);
  loopback?.frames(win.webContents);
  if (settings.profile === 'local') attachConnect(win, { BrowserWindow, session, shell, dialog, macMedia, root,
    attachBrowser(child, matches, target, owned = () => false) {
      const connectedStudio = studioDestination({ url: target });
      attachBrowser(child, { WebContentsView, session, clipboard, access, connected: true },
        matches, url => blocked(url) || connectedStudio(url) || owned(url));
    },
  }, ownAddress, stopping.signal);
  debug.attach(win);
  attachBrowser(win, { WebContentsView, session, clipboard, access, connected: ['client', 'dedicated'].includes(settings.profile) }, ownAddress, blocked);
  primary = win;
  attachMicrophone(win.webContents);
  tray.track(win);
  const contents = win.webContents;
  guardStudioNavigation(contents, {
    ownAddress, shell, retry: () => loadStudio(win), release: child => debug.release(child),
    attachPopup(child) {
      debug.attach(child);
      loopback?.frames(child.webContents);
      attachBrowser(child, { WebContentsView, session, clipboard, access, connected: ['client', 'dedicated'].includes(settings.profile) }, ownAddress, blocked);
    },
  });
  // The hand-off happens once. A slow website is shown as it is after 30 seconds.
  let handingOff = !launch, handedOff = !launch;
  const watchdog = launch && setTimeout(handOff, 30000);
  function handOff() {
    if (handingOff) return;
    handingOff = true;
    clearTimeout(watchdog);
    void animated.then(() => {
      handedOff = true;
      if (win.isDestroyed() || launch.isDestroyed()) return;
      if (launch.isVisible()) win.show();
      launch.destroy();
    });
  }
  // Without a tray, closing the launch window cancels startup, so no hidden window is left behind.
  launch?.on('closed', () => { if (!handedOff && !win.isDestroyed()) win.destroy(); });
  // Every load checks the session, because a restart of the server ends it. A load that signs in reloads once, so
  // the website starts with its session; a second sign-in in a row is not attempted, so a refused password cannot loop.
  let justSignedIn = false;
  contents.on('did-finish-load', async () => {
    if (settings.profile !== 'local') {
      if (justSignedIn) justSignedIn = false;
      else {
        if (!handingOff) progress('Checking session');
        const outcome = await signIn(contents);
        if (outcome !== 'already signed in') console.log(`LGTM Studio desktop: ${outcome}.`);
        if (outcome === 'signed in') { justSignedIn = true; contents.reload(); return; }
      }
    }
    if (handingOff || win.isDestroyed()) return;
    // The offline page hands off at once, so its retry button is reachable.
    if (ownAddress(contents.getURL())) {
      progress('Opening workspace');
      if (!await painted(contents) || handingOff) return;
    }
    progress('Ready', 'ready');
    handOff();
  });
  if (show && !launch) win.once('ready-to-show', () => win.show());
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

/** Shows a startup step at the bottom right of the launch window. The spinner replaces a trailing ellipsis. */
function progress(status, state = '') {
  if (loading && !loading.isDestroyed()) loading.webContents.send('status', status.replace(/…$/, ''), state, debugLabel);
}

/** Opens the launch window, which plays the animation while Studio starts. */
async function openLaunch() {
  const win = new BrowserWindow({
    title: 'LGTM Studio', width: 576, height: 360, center: true, frame: false, resizable: false, fullscreenable: false,
    icon, backgroundColor: '#231e28', show: false,
    webPreferences: { sandbox: true, nodeIntegration: false, contextIsolation: true, devTools: false,
      preload: join(launchFolder, 'preload.cjs') },
  });
  win.webContents.setWindowOpenHandler(() => ({ action: 'deny' }));
  win.webContents.on('will-navigate', event => event.preventDefault());
  win.once('ready-to-show', () => win.show());
  // A damaged launch asset must not keep a working website hidden.
  animated = new Promise(resolve => {
    win.webContents.ipc.once('launch-complete', resolve);
    setTimeout(resolve, 6000);
  });
  await win.loadFile(join(launchFolder, 'index.html')).catch(() => {});
  return win;
}

function onExit(message) {
  if (!stopping.signal.aborted) dialog.showErrorBox('LGTM Studio', message + ' Quit and restart Studio to reconnect.');
}

function work() {
  return {
    role: settings.profile === 'compose' ? 'client' : service?.role ?? settings.role,
    workerId: service?.workerId,
    runnerDir: settings.runnerDir,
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
  let verifyLocal;
  loading = await openLaunch();
  tray.track(loading);
  stopping.signal.throwIfAborted();
  if (settings.role !== 'viewer') {
    progress('Preparing local services');
    if (settings.profile === 'compose') {
      verifyLocal = await startSingleNode(here, settings.data, stopping.signal, onExit, process.env, progress);
      await openInterface(certificate => verifyLocal({ data: certificate.toString() }));
    } else {
      // Enrollment reads the server's revision through the window's own certificate rule.
      trustOwnCertificate(ses);
      service = await startNative({ website: (address, options) => ses.fetch(address.href, options), connectivity: { online: () => net.isOnline(), power: powerMonitor }, diagnostic: debug.service, registerSecret: debug.registerSecret, settings, safeStorage, cookies: ses.cookies, progress, signal: stopping.signal,
        promptWorker: options => dialog.showMessageBox(options), onExit, setRole: tray.setRole });
    }
  }
  stopping.signal.throwIfAborted();
  if (verifyLocal || settings.role === 'viewer') trustOwnCertificate(ses, verifyLocal);
  attachMicrophone = limitPermissions(ses, () => primary, ownAddress, dialog, true, macMedia, origin => loopback?.shown(origin) ?? origin);
  limitLocalCookie(ses.webRequest, settings.url);
  // The server names its own host in what it hands the page. Those requests go to its loopback ports.
  loopback?.route(ses);
  ready = true;
  progress('Connecting to Studio');
  createWindow(false, loading.isDestroyed() ? undefined : loading);
}

/**
 * The packaged interface opens from a loopback address and reaches the configured server from there.
 * So does a website at a plain HTTP network address, because Chromium offers the microphone there.
 * The runner still joins the server at its own address.
 */
async function openInterface(trust) {
  root = await packagedInterface(settings.resources, app.isPackaged || settings.profile === 'compose');
  if (!root && !needsLoopback(settings.url)) return;
  loopback = openLoopback(settings.url, { root, trust });
  Object.assign(settings, { server: settings.url, url: new URL(await loopback.local(settings.url.href)) });
}

async function launch() {
  if (!app.requestSingleInstanceLock()) return app.exit(0);
  try {
    settings = readSettings({ here, userData: app.getPath('userData'), resources: process.resourcesPath, packaged: app.isPackaged });
    if (['client', 'dedicated'].includes(settings.profile)) {
      await openInterface(certificate => Boolean(settings.certificate) && fingerprint(certificate) === settings.certificate);
    } else if (settings.profile === 'local') root = await packagedInterface(settings.resources, app.isPackaged);
    debug = debugPanel({ app, BrowserWindow, session, settings, dialog, ownAddress });
    await app.whenReady();
    app.dock?.setIcon(icon);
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
