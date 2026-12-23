// A development site runs in its own top-level page. It cannot use Studio's
// session, preload or certificate exceptions, even when both use localhost.
import { pickElement, cancelPick, elementText } from './browser-picker.mjs';
import { randomUUID } from 'node:crypto';
import { setTimeout as delay } from 'node:timers/promises';
import { loopback } from './browser-trust.mjs';

// A remote agent's loopback must never fall through to this laptop.
// Load the desktop relay only when a client-side address needs it.
async function forwardBrowser(request) {
  if (!request.connected) return { url: request.url, managed: false };
  const relay = await import('./browser-forward.mjs');
  return relay.forwardBrowser(request);
}

// Treat different loopback names for the same Studio service as one endpoint.
function endpoint(url) {
  const host = url.hostname.replace(/\.$/, '');
  const loopback = host.endsWith('.localhost') || /^(?:localhost|127(?:\.\d+){3}|0\.0\.0\.0|\[::1\]|\[::\]|\[::ffff:7f[\da-f]{2}:[\da-f]+\])$/.test(host);
  return (loopback ? 'localhost' : host) + ':' + (url.port || (url.protocol === 'https:' ? '443' : '80'));
}

export function studioDestination(settings) {
  const blocked = new Set([settings.url, settings.serverURL, settings.runnerURL, settings.editorURL].filter(Boolean).map(url => endpoint(new URL(url))));
  return address => {
    try { return blocked.has(endpoint(new URL(address))); } catch { return true; }
  };
}

export function webAddress(raw, ownAddress) {
  if (typeof raw !== 'string' || !raw.trim() || raw.length > 8192 || /[\u0000-\u001f\\]/.test(raw)) return null;
  let text = raw.trim();
  if (!/^https?:\/\//i.test(text)) {
    if (/^[a-z][\w+.-]*:/i.test(text) && !/^[\w.-]+:\d+(?:[/?#]|$)/.test(text)) return null;
    text = (/^(?:localhost|\d+(?:\.\d+){3}|\[::1\]|[\w.-]+(?=:\d+))(?:[:/?#]|$)/i.test(text) ? 'http://' : 'https://') + text;
  }
  try {
    const u = new URL(text);
    if (u.username || u.password || ownAddress(u.href)) return null;
    return u.href;
  } catch { return null; }
}

export function attachBrowser(win, { WebContentsView, session, clipboard, access, connected = false, forward = forwardBrowser }, ownAddress, blocked = ownAddress) {
  const host = win.webContents;
  const tabs = new Map();
  let active, isolated, nextId = 1;
  let cleared = Promise.resolve();
  const agent = access?.(win, ownAddress, blocked, () => active?.error ? undefined : active?.view?.webContents, report,
    () => !!active?.box && !active.picking && active.view?.getVisible() && win.isVisible() && !win.isMinimized(), { openTab, connected });

  function report() {
    if (!active || host.isDestroyed() || !ownAddress(host.getURL())) return;
    const { view, intended, error, id, picking, notice, inspecting } = active;
    const wc = view?.webContents;
    host.send('studio:browser-state', {
      sharing: agent?.sharing(), active: id, tabs: [...tabs.values()].map(tab => ({ id: tab.id, title: tab.title })),
      url: error || wc?.isLoadingMainFrame() ? intended : wc?.getURL() || intended,
      loading: !!wc?.isLoadingMainFrame(), error, picking, inspecting, notice,
      back: !!wc?.navigationHistory.canGoBack(), forward: !!wc?.navigationHistory.canGoForward(),
    });
  }

  function position(tab) {
    const { view, box, error } = tab;
    if (!view || win.isDestroyed()) return;
    if (tab !== active || !box || error) { view.setVisible(false); return; }
    const { width, height } = win.getContentBounds();
    const zoom = host.getZoomFactor();
    const x = Math.ceil(box.x * zoom), y = Math.ceil(box.y * zoom);
    const w = Math.min(width, Math.floor((box.x + box.width) * zoom)) - x;
    const h = Math.min(height, Math.floor((box.y + box.height) * zoom)) - y;
    if (x < 0 || y < 0 || w < 2 || h < 2) { view.setVisible(false); return; }
    view.setBounds({ x, y, width: w, height: h });
    if (tab.inspecting && [box.viewportWidth, box.viewportHeight].every(n => Number.isInteger(n) && n >= 100 && n <= 4096)) {
      const viewSize = { width: box.viewportWidth, height: box.viewportHeight };
      tab.scale = Math.min(w / viewSize.width, h / viewSize.height);
      view.webContents.enableDeviceEmulation({ screenPosition: 'desktop', viewSize, scale: tab.scale });
      tab.emulated = true;
    } else if (tab.emulated) {
      view.webContents.disableDeviceEmulation();
      tab.emulated = false;
    }
    view.setVisible(true);
  }

  function cancel(tab) {
    if (tab.picking) cancelPick(tab.view.webContents);
    tab.picking = false;
    tab.pickId++;
    tab.notice = '';
  }
  function deactivate(tab) {
    if (tab === active) agent?.stop();
    cancel(tab);
    tab.box = undefined;
    const wc = tab.view?.webContents;
    if (wc && !wc.isDestroyed()) {
      if (tab.emulated) wc.disableDeviceEmulation();
      if (tab.inspecting || wc.isDevToolsOpened()) wc.closeDevTools();
      if (!win.isDestroyed()) tab.view.setVisible(false);
    }
    tab.inspecting = tab.emulated = false;
  }
  function select(tab) {
    if (active && active !== tab) deactivate(active);
    active = tab;
    report();
  }
  function add(focus = true) {
    const tab = { id: nextId++, intended: '', title: '', error: '', notice: '', pickId: 0, generation: 0 };
    tabs.set(tab.id, tab);
    if (focus || !active) select(tab);
    else report();
    return tab;
  }
  function unforward(tab) {
    const previous = tab.forward;
    tab.forward = undefined;
    previous?.controller.abort();
    previous?.close?.();
  }
  function release(tab) {
    unforward(tab);
    deactivate(tab);
    tab.generation++;
    const view = tab.view;
    tab.view = undefined;
    if (!view) return;
    if (!win.isDestroyed()) win.contentView.removeChildView(view);
    if (!view.webContents.isDestroyed()) view.webContents.close();
  }
  function close() {
    agent?.stop();
    active = undefined;
    for (const tab of tabs.values()) release(tab);
    tabs.clear();
    if (!isolated) return;
    const old = isolated;
    isolated = undefined;
    // Clear the temporary session after its final tab, never on a tab switch.
    cleared = Promise.all([old.closeAllConnections(), old.clearAuthCache(), old.clearData()])
      .then(() => { if (!isolated) isolated = old; }, () => {});
  }
  function remove(tab) {
    if (tabs.size === 1) { close(); add(); return; }
    const index = [...tabs.keys()].indexOf(tab.id);
    tabs.delete(tab.id);
    release(tab);
    if (tab === active) active = [...tabs.values()][Math.min(index, tabs.size - 1)];
    report();
  }
  function fail(tab, error) {
    deactivate(tab);
    tab.error = error;
    position(tab);
    report();
  }
  function prepareSession() {
    const partition = session.fromPartition('studio-browser-' + randomUUID(), { cache: false });
    partition.setPermissionCheckHandler(() => false);
    partition.setPermissionRequestHandler((_wc, _name, answer) => answer(false));
    partition.on('will-download', event => event.preventDefault());
    partition.webRequest.onBeforeRequest((details, answer) => {
      // Chromium loads its inspector in this partition. Only its own
      // WebContents may load its bundled frontend, never a guest navigation.
      if (details.url.startsWith('devtools://devtools/bundled/') && partition === isolated &&
          active?.inspecting && details.webContents?.getType() === 'remote') {
        answer({ cancel: false });
        return;
      }
      const url = details.url.replace(/^ws(s?):/i, 'http$1:');
      const main = details.resourceType === 'mainFrame';
      const cancel = partition !== isolated || !tabs.size || blocked(url) || (main && !webAddress(url, blocked));
      if (cancel && main && partition === isolated) {
        const tab = [...tabs.values()].find(t => t.view?.webContents.id === details.webContentsId);
        if (tab) fail(tab, 'blocked');
      }
      answer({ cancel });
    });
    isolated = partition;
  }
  function create(tab) {
    if (!isolated) prepareSession();
    const view = new WebContentsView({ webPreferences: {
      session: isolated, nodeIntegration: false, contextIsolation: true, sandbox: true, webSecurity: true,
      navigateOnDragDrop: false, disableDialogs: true, webviewTag: false,
    } });
    tab.view = view;
    const wc = view.webContents;
    wc.setWindowOpenHandler(() => ({ action: 'deny' }));
    wc.on('will-prevent-unload', event => event.preventDefault());
    wc.on('will-attach-webview', event => event.preventDefault());
    function allowNavigation(event, url, _inPlace, main = true) {
      if (!main || webAddress(url, blocked)) return;
      if (view === tab.view) fail(tab, 'blocked');
      event.preventDefault();
    }
    wc.on('will-navigate', allowNavigation);
    wc.on('will-redirect', allowNavigation);
    // A redirect can leave the approved origin and return before the next poll.
    wc.on('did-redirect-navigation', (_event, url, _inPlace, main) => {
      if (main && tab.view === view) agent?.navigating(wc, url);
    });
    wc.on('did-navigate', () => {
      if (tab.view === view) agent?.navigating(wc, wc.getURL());
    });
    wc.on('did-start-navigation', (_event, url, _inPlace, main) => {
      if (tab.view !== view || !main) return;
      cancel(tab);
      if (tab.forward && URL.parse(url)?.origin !== tab.forward.origin) unforward(tab);
      agent?.navigating(wc, url);
      tab.intended = webAddress(url, blocked) || tab.intended;
      tab.error = '';
      position(tab);
      report();
    });
    for (const event of ['did-navigate', 'did-navigate-in-page', 'did-stop-loading', 'page-title-updated']) {
      wc.on(event, () => {
        if (tab.view !== view) return;
        tab.title = wc.getTitle().slice(0, 120) || URL.parse(tab.intended)?.host || '';
        report();
      });
    }
    wc.on('devtools-closed', () => {
      if (tab.view !== view) return;
      tab.inspecting = false;
      position(tab);
      report();
    });
    wc.on('did-fail-load', (_event, code, _reason, _url, main) => {
      if (tab.view === view && main && code !== -3 && tab.error !== 'blocked') fail(tab, 'failed');
    });
    wc.on('render-process-gone', () => {
      if (tab.view !== view) return;
      release(tab);
      fail(tab, 'failed');
    });
    wc.once('destroyed', () => {
      if (tab.view !== view) return;
      release(tab);
      fail(tab, 'failed');
    });
    view.setVisible(false);
    win.contentView.addChildView(view);
  }

  // Opening and granting are separate. No page content crosses this boundary.
  async function openTab(value, signal) {
    if (tabs.size >= 16) return { error: 'Close an existing browser tab first.' };
    const address = webAddress(value.url, blocked);
    if (!address || !/^https?:\/\//i.test(value.url)) return { error: 'Studio cannot open that address.' };
    const url = new URL(address);
    const focus = value.focus !== false;
    const tab = add(focus);
    const controller = new AbortController();
    const cancel = () => controller.abort();
    signal.addEventListener('abort', cancel, { once: true });
    const current = () => !signal.aborted && tabs.get(tab.id) === tab && (!focus || tab === active) &&
      !host.isDestroyed() && ownAddress(host.getURL());
    const expected = tab.generation;
    try {
      let target = address;
      if (loopback(url)) {
        tab.forward = { controller, origin: url.origin };
        let forwarded;
        try {
          await cleared;
          if (!current() || controller.signal.aborted) return { error: 'The tab was closed or changed.' };
          if (!isolated) prepareSession();
          forwarded = await forward({ win, guestSession: isolated, agentId: value.agentId, url: address, connected, signal: controller.signal });
        } catch {
          if (current() && tab.generation === expected) {
            unforward(tab);
            remove(tab);
          }
          return { error: 'The client development server is unavailable. Start a managed preview or provide a reachable web address.' };
        }
        if (!current() || tab.generation !== expected || controller.signal.aborted) {
          controller.abort();
          forwarded.close?.();
          return { error: 'The tab was closed or changed.' };
        }
        target = webAddress(forwarded.url, blocked);
        if (!target) {
          controller.abort();
          forwarded.close?.();
          remove(tab);
          return { error: 'Studio refused the preview address.' };
        }
        tab.forward = { ...forwarded, controller, origin: new URL(target).origin };
      }
      await open(tab, target);
      // The browser may need a frame to receive bounds after switching views.
      for (let i = 0; i < 250 && current() && !tab.error && tab.generation === expected + 1; i++) {
        const wc = tab.view?.webContents;
        if (wc && !wc.isDestroyed() && !wc.isLoadingMainFrame() && /^https?:/.test(wc.getURL()) &&
          (!focus || (tab.box && tab.view.getVisible()))) {
          if (!focus) return { result: 'Opened in the background. The owner can select and share this tab.' };
          return { wc, managed: tab.forward?.managed === true, origin: new URL(target).origin };
        }
        await delay(50);
      }
      return { error: 'The tab did not become available. Check the website in Studio Browser.' };
    } finally {
      signal.removeEventListener('abort', cancel);
    }
  }

  async function open(tab, raw) {
    const token = ++tab.generation;
    const url = webAddress(raw, blocked);
    if (!url) return fail(tab, 'invalid');
    if (!tab.view) {
      await cleared;
      if (token !== tab.generation || host.isDestroyed() || !ownAddress(host.getURL())) return;
      create(tab);
    }
    tab.intended = url;
    tab.title = new URL(url).host;
    tab.error = '';
    void tab.view.webContents.loadURL(url).catch(e => {
      if (token === tab.generation && tab.error !== 'blocked' && e.code !== 'ERR_ABORTED' && tab.intended === url) fail(tab, 'failed');
    });
    position(tab);
    report();
  }

  async function pick(tab) {
    if (tab.picking) { cancel(tab); report(); return; }
    const token = ++tab.pickId;
    tab.picking = true;
    tab.notice = '';
    report();
    const current = () => token === tab.pickId && tab === active && !host.isDestroyed() && ownAddress(host.getURL());
    try {
      tab.view.webContents.focus();
      const data = await pickElement(tab.view.webContents, () => tab.emulated ? tab.scale : 1);
      if (current() && data && tab.box) {
        clipboard.writeText(elementText(data));
        tab.notice = 'copied';
      }
    } catch { if (current()) tab.notice = 'failed'; }
    if (current()) { tab.picking = false; report(); }
  }

  host.ipc.on('studio:browser', (event, command, value) => {
    if (!event.senderFrame || event.senderFrame !== host.mainFrame || !ownAddress(event.senderFrame.url)) return;
    if (command === 'unshare') { agent?.stop(); return; }
    if (command === 'close') { close(); return; }
    if (command === 'start') { if (!active) add(); else report(); return; }
    if (command === 'new') { if (tabs.size < 16) add(); return; }
    if (command === 'select' && tabs.has(value)) { select(tabs.get(value)); return; }
    if (command === 'remove' && tabs.has(value)) { remove(tabs.get(value)); return; }
    if (!active && command === 'open') add();
    const tab = active;
    if (!tab) return;
    if (command === 'bounds') {
      if (value && value.tab !== tab.id) return;
      tab.box = value && [value.x, value.y, value.width, value.height].every(n => Number.isFinite(n) && n >= 0 && n < 100000) ? value : undefined;
      position(tab);
      return;
    }
    if (command === 'open') {
      if (tab.forward && URL.parse(webAddress(value, blocked))?.origin !== tab.forward.origin) unforward(tab);
      void open(tab, value);
      return;
    }
    if (command === 'reload' && tab.error) { void open(tab, tab.intended); return; }
    if (!tab.view) return;
    const wc = tab.view.webContents;
    if (command === 'stop') { wc.stop(); if (!wc.getURL()) { release(tab); tab.intended = tab.title = ''; report(); } }
    if (command === 'reload') wc.reload();
    if (command === 'back' && wc.navigationHistory.canGoBack()) wc.navigationHistory.goBack();
    if (command === 'forward' && wc.navigationHistory.canGoForward()) wc.navigationHistory.goForward();
    if ((command === 'pick' || command === 'inspect') && !tab.error && webAddress(wc.getURL(), blocked)) {
      if (command === 'pick') { void pick(tab); return; }
      tab.inspecting = !tab.inspecting;
      if (tab.inspecting) wc.openDevTools({ mode: 'detach', activate: false, title: 'Inspect · ' + new URL(wc.getURL()).host });
      else wc.closeDevTools();
      position(tab);
      report();
    }
  });
  host.on('did-start-navigation', (_event, _url, inPlace, main) => {
    if (main && !inPlace) close();
  });
  host.on('render-process-gone', close);
  win.once('closed', close);
}
