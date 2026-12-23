/** A link that leaves Studio opens in the owner's browser only for web addresses. */
function openOutside(shell, address) {
  try {
    const target = new URL(address);
    if (target.protocol === 'https:' || target.protocol === 'http:') void shell.openExternal(target.href);
  } catch { /* An address that does not parse opens nowhere. */ }
}

/** The window name that the interface gives the GitHub App's pages. */
export const GITHUB_WINDOW = 'studio-github';
const CALLBACK = /^\/github\/app\/(created|installed|authorized)$/;

const web = address => {
  const url = URL.parse(address);
  return url && ['https:', 'http:'].includes(url.protocol) ? url : null;
};

// Creating or authorizing a GitHub App leaves Studio and comes back with an answer that only the
// signed-in owner may hand in. The owner's own browser has no session, so GitHub opens in a window
// that shares this one's session. GitHub returns to the server's public address, which can differ
// from the address of this window, so the answer goes to the server from here.
function guardGitHub(win, address, primary, ownAddress, shell) {
  const contents = win.webContents;
  contents.setWindowOpenHandler(({ url }) => { openOutside(shell, url); return { action: 'deny' }; });
  const step = (event, address) => {
    const url = web(address);
    if (!url) return event.preventDefault();
    if (CALLBACK.test(url.pathname)) {
      if (ownAddress(address)) return;
      event.preventDefault();
      const here = new URL(url.pathname + url.search, new URL(primary.getURL()).origin);
      setImmediate(() => { if (!win.isDestroyed()) void win.loadURL(here.href).catch(() => {}); });
      return;
    }
    if (!ownAddress(address)) return;
    // The server is done and names the screen that shows the result.
    event.preventDefault();
    setImmediate(async () => {
      if (!win.isDestroyed()) win.destroy();
      if (primary.isDestroyed()) return;
      const query = url.pathname === '/settings' ? url.search : url.hash.startsWith('#/settings?') ? url.hash.slice(10) : '';
      if (!query) return;
      // The screen may already be open at this address, so it loads again to read the connection.
      try {
        await primary.loadURL(new URL('/#/settings' + query, primary.getURL()).href);
        primary.reload();
      } catch { /* The window shows its own error. */ }
    });
  };
  contents.on('will-navigate', (event, url = event.url) => step(event, url));
  contents.on('will-redirect', (event, url = event.url, _inPlace, main = event.isMainFrame) => { if (main !== false) step(event, url); });
  // The owner may type a password here, so the title names the site and no page can change it.
  win.on('page-title-updated', event => event.preventDefault());
  const name = url => win.setTitle(web(url)?.origin ?? '');
  name(address);
  contents.on('did-navigate', (_event, url) => name(url));
}

export function guardStudioNavigation(primary, { ownAddress, shell, retry, attachPopup, release = () => {} }) {
  function guard(contents) {
    contents.setWindowOpenHandler(({ url, frameName }) => {
      if (contents === primary && frameName === GITHUB_WINDOW && web(url) && !ownAddress(url)) {
        return { action: 'allow', overrideBrowserWindowOptions: { width: 1100, height: 850, title: new URL(url).origin,
          webPreferences: { preload: undefined, contextIsolation: true, sandbox: true, nodeIntegration: false, devTools: false } } };
      }
      if (ownAddress(url)) return { action: contents === primary ? 'allow' : 'deny' };
      openOutside(shell, url);
      return { action: 'deny' };
    });

    function navigate(event, url) {
      if (ownAddress(url)) return;
      event.preventDefault();
      openOutside(shell, url);
    }
    contents.on('will-navigate', (event, url = event.url) => {
      if (contents === primary && url === 'about:blank#retry' && contents.getURL().startsWith('data:')) {
        event.preventDefault();
        retry();
        return;
      }
      navigate(event, url);
    });
    // Electron does not report a page's own navigation to about:blank as will-navigate. The offline page's retry
    // is noted as it starts and runs once the blank page has committed, so the blank page cannot cancel the reload.
    let offlineRetry = false;
    contents.on('did-start-navigation', details => {
      if (details.isMainFrame) {
        offlineRetry = contents === primary && details.url === 'about:blank#retry' && contents.getURL().startsWith('data:');
      }
    });
    contents.on('did-navigate', (_event, url) => {
      if (!offlineRetry || url !== 'about:blank#retry') return;
      offlineRetry = false;
      retry();
    });
    // Redirects also fire for embedded frames. Only guard the window itself.
    contents.on('will-redirect', (event, url = event.url, _inPlace, main = event.isMainFrame) => {
      if (main !== false) navigate(event, url);
    });
  }

  guard(primary);
  primary.on('did-create-window', (child, details) => {
    if (details?.frameName === GITHUB_WINDOW) {
      release(child);
      guardGitHub(child, details.url, primary, ownAddress, shell);
      return;
    }
    guard(child.webContents);
    attachPopup(child);
  });
}
