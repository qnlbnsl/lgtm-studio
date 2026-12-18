// The call UI requests capture after the provider is ready. Chromium may check
// before requesting. Keep microphone checks denied so the native prompt runs.
export function limitPermissions(session, currentWindow, ownAddress, dialog, clipboard = false) {
  const canCopy = (contents, permission) => clipboard && permission === 'clipboard-sanitized-write'
    && !!contents && ownAddress(contents.getURL());
  session.setPermissionCheckHandler(canCopy);
  let prompting = false;
  session.setPermissionRequestHandler((contents, permission, answer, details) => {
    if (canCopy(contents, permission)) return answer(true);
    const win = currentWindow();
    const trusted = () => !!win && win === currentWindow() && !win.isDestroyed() && !!contents &&
      contents === win.webContents && win.isFocused() && ownAddress(contents.getURL());
    if (!dialog || prompting || permission !== 'media' || !details?.isMainFrame ||
        details.mediaTypes?.length !== 1 || details.mediaTypes[0] !== 'audio' ||
        !ownAddress(details.requestingUrl) || !trusted()) return answer(false);
    prompting = true;
    const finish = value => { prompting = false; answer(value); };
    void dialog.showMessageBox(win, {
      type: 'question', message: 'Allow microphone access for this voice call?',
      detail: new URL(details.requestingUrl).origin, buttons: ['Cancel', 'Allow microphone'],
      defaultId: 0, cancelId: 0, noLink: true,
    }).then(({ response }) => finish(response === 1 && trusted()), () => finish(false));
  });
}
