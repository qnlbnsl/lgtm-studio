// A development site runs in its own top-level page. It cannot use Studio's
// session, preload or certificate exceptions, even when both use localhost.
import { randomUUID } from 'node:crypto';

export function webAddress(raw, ownAddress) {
  if (typeof raw !== 'string' || !raw.trim() || raw.length > 8192 || /[\u0000-\u001f\\]/.test(raw)) return null;
  let text = raw.trim();
  if (!/^https?:\/\//i.test(text)) {
    if (/^[a-z][\w+.-]*:/i.test(text) && !/^[\w.-]+:\d+(?:[/?#]|$)/.test(text)) return null;
    text = (/^(?:localhost|127(?:\.\d+){3}|\[::1\]|0\.0\.0\.0)(?:[:/?#]|$)/i.test(text) ? 'http://' : 'https://') + text;
  }
  try {
    const u = new URL(text);
    if (u.username || u.password || ownAddress(u.href)) return null;
    return u.href;
  } catch { return null; }
}

export function attachBrowser(win, { WebContentsView, session }, ownAddress) {
  const host = win.webContents;
  let guest, box, error = '', intended = '';
  function close() {
    if (!guest) return;
    const old = guest;
    guest = undefined;
    error = intended = '';
    if (!win.isDestroyed()) win.contentView.removeChildView(old);
    if (old.webContents && !old.webContents.isDestroyed()) old.webContents.close();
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
  function create() {
    const isolated = session.fromPartition('studio-browser-' + randomUUID(), { cache: false });
    isolated.setPermissionCheckHandler(() => false);
    isolated.setPermissionRequestHandler((_wc, _name, answer) => answer(false));
    isolated.on('will-download', event => event.preventDefault());
    isolated.webRequest.onBeforeRequest((details, answer) => {
      const url = details.url.replace(/^ws(s?):/i, 'http$1:');
      answer({ cancel: ownAddress(url) || (details.resourceType === 'mainFrame' && !webAddress(url, ownAddress)) });
    });
    const view = new WebContentsView({ webPreferences: {
      session: isolated, nodeIntegration: false, contextIsolation: true, sandbox: true, webSecurity: true,
      navigateOnDragDrop: false, disableDialogs: true, webviewTag: false,
    } });
    guest = view;
    const wc = view.webContents;
    wc.setWindowOpenHandler(() => ({ action: 'deny' }));
    wc.on('will-attach-webview', event => event.preventDefault());
    function allowNavigation(event, url, _inPlace, main = true) {
      if (!main || webAddress(url, ownAddress)) return;
      event.preventDefault();
    }
    wc.on('will-navigate', allowNavigation);
    wc.on('will-redirect', allowNavigation);
    wc.on('did-start-navigation', (_event, url, _inPlace, main) => {
      if (guest !== view || !main) return;
      intended = webAddress(url, ownAddress) || '';
      error = '';
      position();
      report();
    });
    for (const event of ['did-navigate', 'did-navigate-in-page', 'did-stop-loading']) {
      wc.on(event, () => { if (guest === view) report(); });
    }
    wc.on('did-fail-load', (_event, code, _reason, _url, main) => {
      if (guest !== view || !main || code === -3) return;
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
  host.ipc.on('studio:browser', (event, command, value) => {
    if (!event.senderFrame || event.senderFrame !== host.mainFrame || !ownAddress(event.senderFrame.url)) return;
    if (command === 'close') { close(); box = undefined; return; }
    if (command === 'bounds') {
      box = value && [value.x, value.y, value.width, value.height].every(n => Number.isFinite(n) && n >= 0 && n < 100000) ? value : undefined;
      position();
      return;
    }
    if (command === 'open') {
      const url = webAddress(value, ownAddress);
      if (!url) {
        error = 'invalid';
        position();
        report();
        return;
      }
      if (!guest) create();
      intended = url;
      error = '';
      const view = guest;
      void view.webContents.loadURL(url).catch(e => {
        if (view !== guest || e.code === 'ERR_ABORTED' || intended !== url) return;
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
    if (command === 'stop') wc.stop();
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
