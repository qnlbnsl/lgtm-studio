/** A link that leaves Studio opens in the owner's browser only for web addresses. */
function openOutside(shell, address) {
  try {
    const target = new URL(address);
    if (target.protocol === 'https:' || target.protocol === 'http:') void shell.openExternal(target.href);
  } catch { /* An address that does not parse opens nowhere. */ }
}

export function guardStudioNavigation(primary, { ownAddress, shell, retry, attachPopup }) {
  function guard(contents) {
    contents.setWindowOpenHandler(({ url }) => {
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
  primary.on('did-create-window', child => {
    guard(child.webContents);
    attachPopup(child);
  });
}
