// A development site runs in its own top-level page. It cannot use Studio's
// session, preload or certificate exceptions, even when both use localhost.
import { randomUUID } from 'node:crypto';

// Treat different loopback names for the same Studio service as one endpoint.
function endpoint(url) {
  const host = url.hostname.replace(/\.$/, '');
  const loopback = host.endsWith('.localhost') || /^(?:localhost|127(?:\.\d+){3}|0\.0\.0\.0|\[::1\]|\[::\]|\[::ffff:7f[\da-f]{2}:[\da-f]+\])$/.test(host);
  return (loopback ? 'localhost' : host) + ':' + (url.port || (url.protocol === 'https:' ? '443' : '80'));
}

export function studioDestination(settings) {
  const blocked = new Set([settings.url, settings.serverURL, settings.clientURL, settings.editorURL].filter(Boolean).map(url => endpoint(new URL(url))));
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

export function attachBrowser(win, { WebContentsView, session }, ownAddress, blocked = ownAddress) {
  const host = win.webContents;
  let guest, box, error = '', intended = '';
  let isolated, generation = 0;
  let cleared = Promise.resolve(true);
  function close() {
    generation++;
    if (!guest) return;
    const old = guest;
    guest = undefined;
    error = intended = '';
    if (!win.isDestroyed()) win.contentView.removeChildView(old);
    if (old.webContents && !old.webContents.isDestroyed()) old.webContents.close();
    // A partition lives until app exit. Reuse it only after removing the
    // previous site's data, connections, workers and HTTP credentials.
    cleared = Promise.all([isolated.closeAllConnections(), isolated.clearAuthCache(), isolated.clearData()])
      .then(() => true, () => false);
  }
  function position() {
    if (!guest) return;
    if (!box || error) { guest.setVisible(false); return; }
    const { width, height } = win.getContentBounds();
    const zoom = host.getZoomFactor();
    const x = Math.ceil(box.x * zoom), y = Math.ceil(box.y * zoom);
    const w = Math.min(width, Math.floor((box.x + box.width) * zoom)) - x;
    const h = Math.min(height, Math.floor((box.y + box.height) * zoom)) - y;
    if (x < 0 || y < 0 || w < 2 || h < 2) { guest.setVisible(false); return; }
    guest.setBounds({ x, y, width: w, height: h });
    guest.setVisible(true);
  }
  function report() {
    if (host.isDestroyed() || !ownAddress(host.getURL())) return;
    const wc = guest?.webContents;
    const history = wc?.navigationHistory;
    host.send('studio:browser-state', {
      url: error || wc?.isLoadingMainFrame() ? intended : wc?.getURL() || intended,
      loading: !!wc?.isLoadingMainFrame(), back: !!history?.canGoBack(), forward: !!history?.canGoForward(), error,
    });
  }
  function prepareSession() {
    isolated = session.fromPartition('studio-browser-' + randomUUID(), { cache: false });
    isolated.setPermissionCheckHandler(() => false);
    isolated.setPermissionRequestHandler((_wc, _name, answer) => answer(false));
    isolated.on('will-download', event => event.preventDefault());
    const partition = isolated;
    isolated.webRequest.onBeforeRequest((details, answer) => {
      const url = details.url.replace(/^ws(s?):/i, 'http$1:');
      const main = details.resourceType === 'mainFrame';
      const cancel = partition !== isolated || !guest || blocked(url) || (main && !webAddress(url, blocked));
      if (cancel && main && guest?.webContents?.id === details.webContentsId) refuse();
      answer({ cancel });
    });
  }
  function refuse() {
    error = 'blocked';
    position();
    report();
  }
  function create() {
    if (!isolated) prepareSession();
    const view = new WebContentsView({ webPreferences: {
      session: isolated, nodeIntegration: false, contextIsolation: true, sandbox: true, webSecurity: true,
      navigateOnDragDrop: false, disableDialogs: true, webviewTag: false,
    } });
    guest = view;
    const wc = view.webContents;
    wc.setWindowOpenHandler(() => ({ action: 'deny' }));
    wc.on('will-prevent-unload', event => event.preventDefault());
    wc.on('will-attach-webview', event => event.preventDefault());
    function allowNavigation(event, url, _inPlace, main = true) {
      if (!main || webAddress(url, blocked)) return;
      if (view === guest) refuse();
      event.preventDefault();
    }
    wc.on('will-navigate', allowNavigation);
    wc.on('will-redirect', allowNavigation);
    wc.on('did-start-navigation', (_event, url, _inPlace, main) => {
      if (guest !== view || !main) return;
      intended = webAddress(url, blocked) || intended;
      error = '';
      position();
      report();
    });
    for (const event of ['did-navigate', 'did-navigate-in-page', 'did-stop-loading']) {
      wc.on(event, () => { if (guest === view) report(); });
    }
    wc.on('did-fail-load', (_event, code, _reason, _url, main) => {
      if (guest !== view || !main || code === -3 || error === 'blocked') return;
      error = 'failed';
      position();
      report();
    });
    wc.on('render-process-gone', () => {
      if (guest !== view) return;
      const url = intended;
      close();
      intended = url;
      error = 'failed';
      report();
    });
    wc.once('destroyed', () => { if (guest === view) { close(); report(); } });
    view.setVisible(false);
    win.contentView.addChildView(view);
  }
  host.ipc.on('studio:browser', async (event, command, value) => {
    if (!event.senderFrame || event.senderFrame !== host.mainFrame || !ownAddress(event.senderFrame.url)) return;
    if (command === 'close') { close(); box = undefined; return; }
    if (command === 'bounds') {
      box = value && [value.x, value.y, value.width, value.height].every(n => Number.isFinite(n) && n >= 0 && n < 100000) ? value : undefined;
      position();
      return;
    }
    if (command === 'open') {
      const token = ++generation;
      const url = webAddress(value, blocked);
      if (!url) {
        error = 'invalid';
        position();
        report();
        return;
      }
      if (!guest) {
        const ready = await cleared;
        if (token !== generation || host.isDestroyed() || !ownAddress(host.getURL())) return;
        // Never reopen data from a partition whose cleanup failed.
        if (!ready) { isolated = undefined; cleared = Promise.resolve(true); }
        create();
      }
      intended = url;
      error = '';
      const view = guest;
      void view.webContents.loadURL(url).catch(e => {
        if (view !== guest || token !== generation || error === 'blocked' || e.code === 'ERR_ABORTED' || intended !== url) return;
        error = 'failed';
        position();
        report();
      });
      position();
      report();
      return;
    }
    if (!guest) return;
    const wc = guest.webContents;
    if (command === 'stop') { wc.stop(); if (!wc.getURL()) { close(); report(); } }
    if (command === 'reload') wc.reload();
    if (command === 'back' && wc.navigationHistory.canGoBack()) wc.navigationHistory.goBack();
    if (command === 'forward' && wc.navigationHistory.canGoForward()) wc.navigationHistory.goForward();
  });
  host.on('did-start-navigation', (_event, _url, inPlace, main) => {
    if (main && !inPlace) { close(); box = undefined; }
  });
  host.on('render-process-gone', close);
  win.once('closed', close);
}
