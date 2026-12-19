// The call UI requests capture after the provider is ready. Chromium may check
// before requesting. Keep microphone checks denied so the native prompt runs.
export function limitPermissions(session, currentWindow, ownAddress, dialog, clipboard = false, macMedia) {
  const canCopy = (contents, permission) => clipboard && permission === 'clipboard-sanitized-write'
    && !!contents && ownAddress(contents.getURL());
  session.setPermissionCheckHandler(canCopy);
  let prompting = false;
  session.setPermissionRequestHandler((contents, permission, answer, details) => {
    if (canCopy(contents, permission)) return answer(true);
    const win = currentWindow();
    const frame = contents?.mainFrame;
    const samePage = () => !!win && win === currentWindow() && !win.isDestroyed() && !!contents &&
      contents === win.webContents && contents.mainFrame === frame && ownAddress(contents.getURL());
    if (!dialog || prompting || permission !== 'media' || !details?.isMainFrame ||
        details.mediaTypes?.length !== 1 || details.mediaTypes[0] !== 'audio' ||
        !ownAddress(details.requestingUrl) || !samePage() || !win.isFocused()) return answer(false);
    prompting = true;
    const finish = value => { prompting = false; answer(value); };
    async function focused() {
      if (!samePage()) return false;
      // A macOS sheet can return its result before its parent regains focus.
      if (macMedia && !win.isFocused()) {
        await new Promise(resolve => {
          const done = () => {
            clearTimeout(timer);
            win.off('focus', done);
            win.off('closed', done);
            resolve();
          };
          const timer = setTimeout(done, 750);
          win.once('focus', done);
          win.once('closed', done);
        });
      }
      return samePage() && win.isFocused();
    }
    async function approve() {
      const { response } = await dialog.showMessageBox(win, {
        type: 'question', message: 'Allow microphone access for this voice call?',
        detail: new URL(details.requestingUrl).origin, buttons: ['Cancel', 'Allow microphone'],
        defaultId: 0, cancelId: 0, noLink: true,
      });
      if (response !== 1 || !await focused()) return false;
      if (!macMedia) return true;
      const status = macMedia.getMediaAccessStatus('microphone');
      if (status === 'granted') return true;
      if (status === 'not-determined' && await macMedia.askForMediaAccess('microphone')) return focused();
      if (samePage()) {
        void dialog.showMessageBox(win, {
          type: 'warning', message: 'macOS blocked microphone access.',
          detail: status === 'restricted' ? 'A restriction on this Mac prevents microphone access.' :
            'In System Settings → Privacy & Security → Microphone, allow LGTM Studio, then quit and reopen the app.',
        }).catch(() => {});
      }
      return false;
    }
    void approve().then(value => finish(value && samePage() && win.isFocused()), () => finish(false));
  });
}
