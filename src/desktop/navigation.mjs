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
