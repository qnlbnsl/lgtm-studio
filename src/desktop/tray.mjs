const titles = {
  single: 'lgtm-studio',
  server: 'lgtm-studio · Server',
  client: 'lgtm-studio · Client',
  both: 'lgtm-studio · Server + Client',
};

// A check mark in a speech bubble. macOS supplies the ink for its menu bar.
// Elsewhere the white border keeps the bubble visible on a dark taskbar.
function studioIcon(nativeImage, template) {
  const rows = [
    '  ++++++++++++  ',
    ' +############+ ',
    '+##############+',
    '+##########++##+',
    '+#########++###+',
    '+########++####+',
    '+###++##++#####+',
    '+####++++######+',
    '+#####++#######+',
    '+##############+',
    '+##############+',
    ' +############+ ',
    '  +####+++++++  ',
    '  +###+         ',
    '  +#++          ',
    '  ++            ',
  ];
  const pixels = Buffer.alloc(16 * 16 * 4);
  const bitmap = rows.join('');
  for (let index = 0; index < bitmap.length; index++) {
    const pixel = bitmap[index];
    if (pixel === '#') pixels[index * 4 + 3] = 255;
    if (pixel === '+' && !template) pixels.writeUInt32LE(0xffffffff, index * 4);
  }
  const icon = nativeImage.createFromBitmap(pixels, { width: 16, height: 16 });
  if (template) icon.setTemplateImage(true);
  return icon;
}

function impact(role, profile) {
  if (profile === 'compose') {
    return 'Quitting stops the local client. The Compose server and other clients keep running.';
  }
  if (role === 'client') {
    return 'Quitting stops this client and interrupts its work. The remote server and other clients keep running.';
  }
  const local = role === 'server' ? 'the local server' : 'the local client and server';
  return `Quitting stops ${local}. Any other machines using this server will lose their connection.`;
}

async function workSummary(describeWork) {
  let timer;
  try {
    const timeout = new Promise(resolve => { timer = setTimeout(resolve, 5000); });
    return await Promise.race([describeWork(), timeout]);
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
  }
}

/** Install once in the primary process, after Electron is ready. */
export function installTray({ app, Tray, Menu, MenuItem, nativeImage, dialog, role, profile, open, signIn, describeWork, stop, platform = process.platform }) {
  const mac = platform === 'darwin';
  let state = 'running';
  function reopen() {
    if (state === 'running') open();
  }
  app.on('activate', reopen);
  app.on('second-instance', reopen);

  // A website-only window has no local services to keep alive or shut down.
  if (role === 'viewer') {
    if (mac) app.on('window-all-closed', () => {});
    return { track() {}, setRole() {}, quit: () => app.quit() };
  }

  const tray = new Tray(studioIcon(nativeImage, mac));
  const actions = [];
  if (profile === 'local') {
    actions.push({ label: 'Sign in to local Studio', click: () => state === 'running' && signIn() });
    // Some Linux desktops do not display a tray.
    const menu = Menu.getApplicationMenu();
    if (menu) {
      menu.append(new MenuItem({ label: 'Studio', submenu: actions }));
      Menu.setApplicationMenu(menu);
    }
  }
  function setRole(next) {
    role = next;
    const label = titles[role];
    tray.setToolTip(label);
    if (mac) tray.setTitle(label);
    tray.setContextMenu(Menu.buildFromTemplate([
      { label, enabled: false },
      { type: 'separator' },
      { label: 'Open Studio', click: reopen },
      ...actions,
      { label: 'Quit', click: quit },
    ]));
  }
  setRole(role);
  if (!mac) tray.on('click', reopen);
  app.once('will-quit', () => tray.destroy());

  // A closed renderer or a gap between the startup and primary windows must
  // also leave the services running. Electron quits by default on Windows.
  app.on('window-all-closed', () => {});
  function track(win) {
    win.on('close', event => {
      if (state === 'exiting') return;
      event.preventDefault();
      win.hide();
    });
  }

  // Cancel the first quit synchronously, before any optional debug helper
  // starts flushing. Only the final app.quit() may close windows and exit.
  app.prependListener('before-quit', event => {
    if (state === 'exiting') return;
    event.preventDefault();
    void quit();
  });
  async function quit() {
    if (state !== 'running') return;
    state = 'confirming';
    const work = await workSummary(describeWork);
    try {
      const answer = await dialog.showMessageBox({
        type: 'warning', title: titles[role], message: 'Quit LGTM Studio?',
        detail: [work || 'Studio could not check for running work. Active work may be interrupted.',
          impact(role, profile), 'Unsaved edits in open windows will be lost.'].join('\n\n'),
        buttons: ['Cancel', 'Stop and Quit'], defaultId: 0, cancelId: 0,
      });
      if (answer.response !== 1) {
        state = 'running';
        return;
      }
    } catch {
      state = 'running';
      dialog.showErrorBox('LGTM Studio', 'Could not open the quit dialog. Studio is still running.');
      return;
    }
    state = 'stopping';
    try {
      await stop();
    } catch {
      dialog.showErrorBox('LGTM Studio', 'Some local services may still be running. Check their status before reopening Studio.');
    }
    state = 'exiting';
    app.quit();
  }

  return { track, setRole, quit };
}
