// The Mac app asks explicitly before getUserMedia. A denied Chromium check
// need not lead to a request, so the request handler alone cannot start consent.
export function limitPermissions(session, currentWindow, ownAddress, dialog, clipboard = false, macMedia, shown = origin => origin, isEditor = _address => false) {
  const canCopy = (contents, permission) => clipboard && permission === 'clipboard-sanitized-write'
    && !!contents && ownAddress(contents.getURL());
  // Only the currently mounted packaged editor can read the system clipboard.
  function canPaste(contents, permission, details) {
    if (!clipboard || permission !== 'clipboard-read' || !contents || details?.isMainFrame !== false) return false;
    const win = currentWindow();
    return contents === win?.webContents && win.isFocused() && ownAddress(contents.getURL()) && isEditor(details.requestingUrl);
  }
  let prompting = false, generation = 0, approval;

  function page(contents, frame) {
    const win = currentWindow();
    const started = generation;
    const samePage = () => started === generation && !!win && win === currentWindow() && !win.isDestroyed() &&
      !!contents && contents === win.webContents && !!frame && contents.mainFrame === frame &&
      ownAddress(contents.getURL()) && ownAddress(frame.url);
    const active = () => samePage() && win.isFocused();
    return { win, contents, frame, samePage, active };
  }

  async function approve({ win, frame, samePage, active }, legacy) {
    if (!dialog || prompting || !samePage()) return 'unavailable';
    if (!active()) return 'focus';
    async function focused() {
      // A macOS sheet can return its result before its parent regains focus.
      if (macMedia && samePage() && !win.isFocused()) {
        await new Promise(resolve => {
          const done = () => {
            clearTimeout(timer);
            win.off('focus', done);
            win.off('closed', done);
            resolve(undefined);
          };
          const timer = setTimeout(done, 750);
          win.once('focus', done);
          win.once('closed', done);
        });
      }
      return active();
    }
    prompting = true;
    try {
      const { response } = await dialog.showMessageBox(win, {
        type: 'question', message: 'Allow microphone access for this voice call?',
        detail: shown(new URL(frame.url).origin), buttons: ['Cancel', 'Allow microphone'],
        defaultId: 0, cancelId: 0, noLink: true,
      });
      if (response !== 1) return 'canceled';
      if (!await focused()) return 'focus';
      if (!macMedia) return 'granted';
      let status = macMedia.getMediaAccessStatus('microphone');
      if (status === 'granted') return 'granted';
      if (status === 'not-determined') {
        if (await macMedia.askForMediaAccess('microphone')) return await focused() ? 'granted' : 'focus';
        status = macMedia.getMediaAccessStatus('microphone');
      }
      if (status !== 'denied' && status !== 'restricted') return 'unavailable';
      if (legacy && samePage()) {
        void dialog.showMessageBox(win, {
          type: 'warning', message: 'macOS blocked microphone access.',
          detail: status === 'restricted' ? 'A restriction on this Mac prevents microphone access.' :
            'In System Settings → Privacy & Security → Microphone, allow LGTM Studio, then quit and reopen the app.',
        }).catch(() => {});
      }
      return status;
    } catch {
      return 'unavailable';
    } finally {
      prompting = false;
    }
  }

  const trustedMedia = (permission, details) => permission === 'media' && details?.isMainFrame &&
    ownAddress(details.requestingUrl) && (!details.securityOrigin || ownAddress(details.securityOrigin));
  const approved = contents => approval && approval.contents === contents &&
    Date.now() < approval.expires && approval.active();
  session.setPermissionCheckHandler((contents, permission, origin, details) =>
    canCopy(contents, permission) || (canPaste(contents, permission, details) && isEditor(origin)) ||
    !!(trustedMedia(permission, details) && details.mediaType === 'audio' &&
      ownAddress(origin) && approved(contents)));
  session.setPermissionRequestHandler((contents, permission, answer, details) => {
    if (canCopy(contents, permission) || canPaste(contents, permission, details)) return answer(true);
    if (!trustedMedia(permission, details) || details.mediaTypes?.length !== 1 ||
        details.mediaTypes[0] !== 'audio') return answer(false);
    if (approved(contents)) {
      approval = undefined;
      return answer(true);
    }
    // Other platforms and older Studio websites request through Chromium.
    const source = page(contents, contents?.mainFrame);
    void approve(source, true).then(result => answer(result === 'granted' && source.active()), () => answer(false));
  });

  return function attachMicrophone(contents) {
    if (!macMedia) return;
    contents.on('blur', () => { approval = undefined; });
    contents.on('did-start-navigation', event => {
      if (event.isMainFrame && !event.isSameDocument) {
        generation++;
        approval = undefined;
      }
    });
    contents.ipc.handle('studio:microphone', async event => {
      const source = page(contents, event.senderFrame);
      if (!source.samePage()) return 'unavailable';
      approval = undefined;
      const result = await approve(source, false);
      if (result !== 'granted') return result;
      if (!source.active()) return 'focus';
      // Bound the opportunity to start capture even if the renderer crashes.
      approval = { ...source, expires: Date.now() + 5000 };
      return 'granted';
    });
    contents.ipc.handle('studio:microphone-finished', event => {
      if (approval?.contents === contents && approval.frame === event.senderFrame) approval = undefined;
    });
  };
}
