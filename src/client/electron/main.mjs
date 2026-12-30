import { limitPermissions } from './voice-permissions.mjs';
// Electron keeps one background owner of the configured services. Windows can
// be hidden, reopened or recreated without launching a second set of children.
import { app, BrowserWindow, WebContentsView, clipboard, dialog, Menu, MenuItem, nativeImage, net, powerMonitor, safeStorage, session, shell, systemPreferences, Tray } from 'electron';
import { attachBrowser, studioDestination } from './browser.mjs';
import { createBrowserAccess } from './browser-access.mjs';
import { chromeTabs, watchChrome, runChrome, runGuest } from './browser-agent.mjs';
import { enrolledMachine, privateFile, readComputer, startNative } from './native.mjs';
import { installedCopy, openAddons } from './addons.mjs';
import { createDesktop } from './desktop.mjs';
import { PERSONAL, matches, savedChoice } from './sites.mjs';
import { watchUpdates } from './updates.mjs';
import { guardStudioNavigation } from './navigation.mjs';
import { limitLocalCookie } from './local-sessions.mjs';
import { interfacePresent, packagedInterface, serveChoice } from './hosting.mjs';
import { fingerprint, needsLoopback, openLoopback } from './loopback.mjs';
import { WorkerCancelled } from './windows-worker.mjs';
import { readSettings } from './settings.mjs';
import { PRODUCT, WEB_CONTRACT } from './contract.mjs';
import { startSingleNode } from './single-node.mjs';
import { personalLogs } from './service-logs.mjs';
import { installTray } from './tray.mjs';
import { describeWork, finishLocalWork, stopLocalWork } from './work.mjs';
import { existsSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { getServer, signIn as signInCall } from './calls.mjs';

const here = dirname(fileURLToPath(import.meta.url));
const launchFolder = join(here, 'launch');
const icon = join(launchFolder, 'icon.png');
// LGTM_DESKTOP_DEBUG=true labels the startup step in the launch window.
const debugLabel = process.env.LGTM_DESKTOP_DEBUG === 'true';
const macMedia = process.platform === 'darwin' ? systemPreferences : undefined;
const stopping = new AbortController();
const logs = personalLogs(BrowserWindow);
const access = createBrowserAccess({ dataDirectory: () => app.getPath('userData'), dialog, chromeTabs, watchChrome, runChrome, runGuest });
// `site` is what the window shows. `desktop` exists when the person chooses the installation in the app.
let addons, settings, tray, primary, loading, service, site, desktop, updates, root, editorRoot, ready = false;
let startup, animated = Promise.resolve();

/** True for an address of the interface that the window shows. */
const ownAddress = address => !!site?.owns(address);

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
  const code = `(async () => {
    const call = (path, body) => fetch(path, {
      method: 'POST', credentials: 'include',
      headers: { 'content-type': 'application/json', 'connect-protocol-version': '1' },
      body: JSON.stringify(body),
    }).then((r) => r.json());
    const server = await call('${getServer}', {});
    if (server.product !== '${PRODUCT}') return 'the address does not answer as an LGTM Studio server, so the password was not sent';
    if (server.contract !== ${WEB_CONTRACT}) return 'the server speaks another contract revision, so the password was not sent';
    if (server.signedIn) return 'already signed in';
    const reply = await call('${signInCall}', { password: ${JSON.stringify(password)} });
    return reply.result === 'SIGN_IN_RESULT_SIGNED_IN' ? 'signed in' : 'the server refused the password';
  })()`;
  try {
    return await contents.executeJavaScriptInIsolatedWorld(SIGN_IN_WORLD, [{ code }]);
  } catch {
    return 'the sign-in did not reach the server';
  }
}

/**
 * Resolves 'painted' once the website has mounted and painted its first screen, 'missing' if one of its scripts did
 * not load, 'empty' if it has mounted nothing after two minutes, or '' if a navigation interrupted it.
 */
async function painted(contents) {
  try {
    return await contents.executeJavaScriptInIsolatedWorld(SIGN_IN_WORLD, [{ code: `
      new Promise(resolve => {
        const end = performance.now() + 120000;
        const failed = file => file.name.startsWith(location.origin + '/') && /\\.m?js$/.test(new URL(file.name).pathname) &&
          (!file.responseStatus || file.responseStatus >= 400);
        function check() {
          if (document.querySelector('#app > *')) requestAnimationFrame(() => requestAnimationFrame(() => resolve('painted')));
          else if (performance.getEntriesByType('resource').some(failed)) resolve('missing');
          else if (performance.now() > end) resolve('empty');
          else setTimeout(check, 50);
        }
        check();
      })` }]);
  } catch {
    return '';
  }
}

/**
 * Creates the Studio window. During startup the launch window stays in front until the animation has finished and the
 * website has painted, or until the website gives up and shows its own retry page.
 */
function createWindow(show, launch, previous) {
  const current = site, { loopback } = current;
  const personal = current.profile === 'local', guest = current.profile !== 'local' && current.profile !== 'compose';
  const bounds = previous && !previous.isDestroyed() ? previous.getBounds() : { width: 1440, height: 900 };
  const win = new BrowserWindow({
    ...bounds, title: current.server && desktop ? 'LGTM Studio · ' + current.server.origin : 'LGTM Studio', show: false, icon,
    webPreferences: { contextIsolation: true, sandbox: true, nodeIntegration: false, devTools: false, session: current.session,
      preload: join(here, current.profile === 'server' ? 'connected-browser.cjs' : 'browser-preload.cjs'),
      // The page names the server it is connected to, not the loopback address it loaded from.
      additionalArguments: [...(current.server ? ['--studio-server=' + current.server.host] : []),
        ...(desktop ? ['--studio-site=' + ({ local: 'personal', server: 'server' }[current.profile] ?? 'choice')] : [])] },
  });
  const destination = studioDestination({ ...settings, url: current.url, runnerURL: current.server, editorURL: personal ? native()?.editorURL : undefined });
  const blocked = url => destination(url) || !!loopback?.owns(url);
  const browser = { WebContentsView, session, clipboard, access, connected: guest };
  if (current.server) loopback?.frames(win.webContents);
  loopback?.attachFrames(win.webContents, address => !stopping.signal.aborted && site === current && current.owns(address));
  if (desktop) {
    const host = win.webContents;
    host.ipc.handle('studio:desktop', (event, action, value) => {
      if (stopping.signal.aborted || !event.senderFrame || event.senderFrame !== host.mainFrame || !current.owns(event.senderFrame.url)) return;
      return desktop.command(current, action, value);
    });
  }
  win.webContents.ipc.handle('studio:addons', (event, action, value) => {
    if (stopping.signal.aborted || !event.senderFrame || event.senderFrame !== win.webContents.mainFrame || !current.owns(event.senderFrame.url)) return;
    return addons.command(action, value);
  });
  // The owner may type a password here, so the title names the server and no page can change it.
  if (current.server && desktop) win.on('page-title-updated', event => event.preventDefault());
  attachBrowser(win, browser, current.owns, blocked);
  primary = win;
  current.attachMicrophone?.(win.webContents);
  tray.track(win);
  const contents = win.webContents;
  guardStudioNavigation(contents, {
    ownAddress: current.owns, shell, retry: () => loadStudio(win, current), restart: () => { void explain(win); restartStudio(); },
    attachPopup(child) {
      if (current.server) loopback?.frames(child.webContents);
      attachBrowser(child, browser, current.owns, blocked);
    },
  });
  // The hand-off happens once. A slow website is shown as it is after 30 seconds.
  let handingOff = !launch, handedOff = !launch;
  const shown = Promise.withResolvers();
  if (handedOff) shown.resolve(undefined);
  const watchdog = launch && setTimeout(handOff, 30000);
  function handOff() {
    if (handingOff) return;
    handingOff = true;
    clearTimeout(watchdog);
    void animated.then(() => {
      handedOff = true;
      shown.resolve(undefined);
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
  // An answer without a website, such as 404, is a finished load with an empty white page.
  let empty = false;
  contents.on('did-navigate', (_event, address, status) => {
    if (current.owns(address)) explained.delete(win);
    empty = current.owns(address) && (status === 404 || status >= 500);
    if (empty) void explain(win);
    // Reload on the page that explains a failure tries the website again.
    else if (address.startsWith('data:') && !explained.delete(win)) loadStudio(win, current);
  });
  // Every way to load the website ends here when it fails, also Reload. Another load that takes over is no failure.
  contents.on('did-fail-load', (_event, code, _text, address, main) => {
    if (main && code !== -3 && current.owns(address)) void explain(win);
  });
  contents.on('did-finish-load', async () => {
    if (empty) return;
    if (!personal && !desktop) {
      if (justSignedIn) justSignedIn = false;
      else {
        if (!handingOff) progress('Checking session');
        const outcome = await signIn(contents);
        if (outcome !== 'already signed in') console.log(`LGTM Studio desktop: ${outcome}.`);
        if (outcome === 'signed in') { justSignedIn = true; contents.reload(); return; }
      }
    }
    if (win.isDestroyed()) return;
    // The offline page hands off at once, so its retry button is reachable.
    if (ownAddress(contents.getURL())) {
      if (!handingOff) progress('Opening workspace');
      const result = await painted(contents);
      if (win.isDestroyed()) return;
      // The page itself arrived, but the window would stay empty.
      if (result === 'missing' || result === 'empty') void explain(win, result === 'missing');
      if (result !== 'painted') return;
    }
    if (handingOff) return;
    progress('Ready', 'ready');
    handOff();
  });
  if (show && !launch) win.once('ready-to-show', () => win.show());
  loadStudio(win, current);
  return shown.promise;
}

function loadStudio(win, current) {
  explained.delete(win);
  // did-fail-load explains a failure.
  void win.loadURL(current.url.href).catch(() => {});
}

/** The windows whose explanation is on its way. */
const explained = new WeakSet();

/** Says in the window why it has no website, with the one action that can help. */
async function explain(win, incomplete = false) {
  if (explained.has(win)) return;
  explained.add(win);
  const gone = Boolean(root) && (incomplete || !await interfacePresent(root));
  // A load that started meanwhile replaces the explanation.
  if (win.isDestroyed() || stopping.signal.aborted || !explained.has(win)) return;
  const [title, text, action, label] = !gone
    ? ['Studio could not reach the website', 'Check the server and your connection.', 'retry', 'Try again']
    : existsSync(process.execPath)
      ? ['The files of LGTM Studio were replaced', 'The interface that this window used is gone. A restart opens the installed version.', 'restart', 'Restart Studio']
      : ['LGTM Studio was moved or removed', 'The interface that this window used is gone. LGTM Studio opens again from its new location.', 'restart', 'Quit Studio'];
  const page = '<meta name="color-scheme" content="light dark"><title>LGTM Studio</title>' +
    `<main style="font:16px system-ui;padding:24px"><h2>${title}</h2><p>${text}</p>` +
    `<button onclick="location.href='about:blank#${action}'">${label}</button></main>`;
  void win.loadURL('data:text/html;charset=utf-8,' + encodeURIComponent(page)).catch(() => {});
}

/** Ends the app after the usual question about running work, and starts the installed version if there is one. */
function restartStudio() {
  tray.quit(() => { if (existsSync(process.execPath)) app.relaunch(); });
}

/** Ends every window of an installation that the person left, with its microphone, previews and streams. */
function closeWindows(previous) {
  for (const win of BrowserWindow.getAllWindows()) {
    if (win !== primary && win.webContents.session === previous.session) win.destroy();
  }
}

const native = () => desktop ? desktop.service : service;

function open() {
  const win = ready ? primary : loading;
  if (!win || win.isDestroyed()) {
    if (ready) createWindow(true);
    return;
  }
  if (win.isMinimized()) win.restore();
  win.show();
  win.focus();
  if (ready && win.webContents.getURL().startsWith('data:')) loadStudio(win, site);
}

// Only an explicit native menu choice can resume a signed-out local window.
async function signInLocal() {
  if (!ready || stopping.signal.aborted) return;
  try {
    if (desktop && desktop.active?.key !== PERSONAL) await desktop.open(PERSONAL);
    const changed = await native().signIn();
    if (stopping.signal.aborted) return;
    if (changed && primary && !primary.isDestroyed()) loadStudio(primary, site);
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
    win.webContents.ipc.once('launch-complete', () => resolve());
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
    fetch: settings.profile === 'local' ? service.fetch : ((path, init) => session.defaultSession.fetch(new URL(path, site.url).href,
      { ...init, credentials: 'include', redirect: 'error' })),
  };
}

async function stop() {
  await addons?.closing().catch(() => {});
  if (desktop) {
    await desktop.stopAll(() => stopping.abort());
    return startup.catch(() => {});
  }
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
  tray = installTray({ app, Tray, Menu, MenuItem, nativeImage, dialog, role: desktop ? 'studio' : settings.role, profile: settings.profile,
    showLogs: () => void logs.show().catch(() => dialog.showErrorBox('LGTM Studio', 'Personal logs unavailable')),
    signIn: signInLocal, installations: () => desktop?.installations().map(({ key, name, running }) => ({ name, running,
      start: () => void desktop.start(key).catch(error => dialog.showErrorBox('LGTM Studio', error.message)),
      open: () => void desktop.open(key).then(open, error => dialog.showErrorBox('LGTM Studio', error.message)),
      stop: () => void desktop.requestStop(key).catch(error => dialog.showErrorBox('LGTM Studio', error.message)) })) ?? [],
    update: () => updates?.offer && { ...updates.offer, accept: () => updates.accept() },
    open, describeWork: () => !ready ? 'Studio is still starting.' : desktop ? desktop.describeAll() : describeWork(work()),
    finish: options => desktop ? desktop.finishAll(options) : finishLocalWork(work(), options), stop });
  // Do not present a machine certificate to a site in a guest session.
  app.on('select-client-certificate', (event, contents, _url, _list, answer) => {
    if (contents?.session === session.defaultSession || contents?.session === site?.session) return;
    event.preventDefault();
    answer();
  });
  // A renderer with unsaved changes must not leave a half-stopped desktop after confirmation.
  app.on('web-contents-created', (_event, contents) => {
    contents.on('will-prevent-unload', event => { if (stopping.signal.aborted) event.preventDefault(); });
  });
  // A checkout reloads its interface from the development server and has no release to look for.
  if (app.isPackaged) updates = watchUpdates({ version: app.getVersion(), appPath: app.getAppPath(), fetch: net.fetch.bind(net), signal: stopping.signal,
    openExternal: address => shell.openExternal(address), restart: () => tray.quit(() => app.relaunch()),
    changed(offer) {
      tray.setRole();
      if (primary && !primary.isDestroyed()) primary.webContents.send('studio:desktop-state', { update: offer });
    } });
  await ses.clearCache();
  let verifyLocal;
  loading = await openLaunch();
  tray.track(loading);
  stopping.signal.throwIfAborted();
  if (desktop) return startChosen();
  if (settings.role !== 'viewer') {
    progress('Preparing local services');
    if (settings.profile === 'compose') {
      verifyLocal = await startSingleNode(here, settings.data, stopping.signal, onExit, process.env, progress);
      await openInterface(certificate => verifyLocal({ data: certificate.toString() }));
    } else {
      // Enrollment reads the server's revision through the window's own certificate rule.
      trustOwnCertificate(ses);
      service = await startNative({ logs, website: (address, options) => ses.fetch(address.href, options), connectivity: { online: () => net.isOnline(), power: powerMonitor }, settings, safeStorage, cookies: ses.cookies, progress, signal: stopping.signal,
        promptWorker: options => dialog.showMessageBox(options), onExit, setRole: tray.setRole });
    }
  }
  stopping.signal.throwIfAborted();
  if (verifyLocal || settings.role === 'viewer') trustOwnCertificate(ses, verifyLocal);
  site = configuredSite(ses);
  ready = true;
  progress('Connecting to Studio');
  void createWindow(false, loading.isDestroyed() ? undefined : loading);
}

/** The one site of a configured profile, in the desktop's own session. */
function configuredSite(ses) {
  const { url, server, profile } = settings;
  const owns = matches(url);
  const attachMicrophone = limitPermissions(ses, () => primary, owns, dialog, true, macMedia, loopback.shown, loopback.isEditor);
  limitLocalCookie(ses.webRequest, url);
  // The server names its own host in what it hands the page. Those requests go to its loopback ports.
  if (server) loopback?.route(ses);
  return { key: PERSONAL, name: 'Personal', profile, url, server, session: ses, loopback, owns, attachMicrophone };
}

/** Starts the app without a configured profile: the remembered installation, or the choice of one. */
async function startChosen() {
  ready = true;
  progress('Opening Studio');
  await desktop.begin();
}

function prepareDesktop() {
  let personal;
  return createDesktop({ settings, root, editorRoot, session, dialog, macMedia, signal: stopping.signal, choice: savedChoice(settings.choiceFile),
    currentWindow: () => primary,
    personalSite: () => personal ??= configuredSite(session.defaultSession),
    async choiceSite() {
      const page = await serveChoice(root);
      const ses = session.fromPartition('studio-choice', { cache: false });
      // The page that asks which Studio to open needs no permission.
      ses.setPermissionRequestHandler((_contents, _permission, answer) => answer(false));
      return { key: null, profile: 'choice', url: page.url, owns: matches(page.url), session: ses, close: () => page.close() };
    },
    computer: () => readComputer({ resources: settings.resources, signal: stopping.signal }),
    enrolled: folder => enrolledMachine(folder, settings.resources),
    startNative: (chosen, onExit, website = fetch) => startNative({ logs, website, settings: chosen, safeStorage, cookies: session.defaultSession.cookies,
      connectivity: { online: () => net.isOnline(), power: powerMonitor },
      progress, signal: stopping.signal, promptWorker: options => dialog.showMessageBox(options), onExit }),
    async show(next, previous) {
      const old = primary;
      site = next;
      const launch = loading && !loading.isDestroyed() ? loading : undefined;
      const visible = !old || old.isDestroyed() || old.isVisible();
      const shown = createWindow(!launch && visible, launch, old);
      if (!launch) await new Promise(resolve => { const win = primary; win.once('ready-to-show', resolve); win.once('closed', resolve); });
      else await shown;
      if (previous && previous !== next) closeWindows(previous);
      if (old && !old.isDestroyed()) old.destroy();
    },
    changed: () => tray?.setRole(), updates: () => updates,
  });
}

/**
 * The packaged interface opens from a loopback address and reaches the configured server from there.
 * So does a website at a plain HTTP network address, because Chromium offers the microphone there.
 * The runner still joins the server at its own address.
 */
let loopback;
async function openInterface(trust) {
  root = await packagedInterface(settings.resources, app.isPackaged || settings.profile === 'compose');
  loopback = openLoopback(settings.url, { root, editorRoot, trust });
  if (!root && !needsLoopback(settings.url)) return;
  Object.assign(settings, { server: settings.url, url: new URL(await loopback.local(settings.url.href)) });
}

async function launch() {
  if (!app.requestSingleInstanceLock()) return app.exit(0);
  try {
    settings = readSettings({ here, userData: app.getPath('userData'), resources: process.resourcesPath, packaged: app.isPackaged });
    editorRoot = await packagedInterface(settings.resources, app.isPackaged, 'editor');
    if (['client', 'dedicated'].includes(settings.profile)) {
      await openInterface(certificate => Boolean(settings.certificate) && fingerprint(certificate) === settings.certificate);
    } else if (settings.profile === 'local') {
      root = await packagedInterface(settings.resources, app.isPackaged || settings.choose);
      loopback = openLoopback(settings.url, { editorRoot });
    }
    addons = await openAddons({ file: join(app.getPath('userData'), 'addons.json'), resources: settings.resources, signal: stopping.signal,
      installed: await installedCopy({ version: app.getVersion(), appPath: app.getAppPath() }) });
    await app.whenReady();
    if (settings.choose) desktop = prepareDesktop();
    app.dock?.setIcon(icon);
    startup = start();
    await startup;
  } catch (error) {
    if (stopping.signal.aborted) return;
    stopping.abort();
    await (desktop ? desktop.stopAll(() => {}) : service?.stop())?.catch(() => {});
    if (error instanceof WorkerCancelled) return app.exit(0);
    if (settings?.profile === 'local' && app.isReady()) {
      loading?.destroy();
      const { response } = await dialog.showMessageBox({ type: 'error', title: 'LGTM Studio',
        message: error.message, buttons: ['Quit', 'Show Personal logs'], cancelId: 0 });
      if (response === 1) {
        const viewer = await logs.show().catch(() => undefined);
        if (viewer && !viewer.isDestroyed()) await new Promise(resolve => viewer.once('closed', resolve));
      }
    } else dialog.showErrorBox('LGTM Studio', error.message);
    app.exit(1);
  }
}

void launch();
