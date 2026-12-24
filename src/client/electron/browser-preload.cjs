// Only the trusted Studio window gets a preload. Never expose IPC or its event.
const { contextBridge, ipcRenderer } = require('electron');
if (process.isMainFrame && /^https?:$/.test(location.protocol)) {
  const site = process.argv?.find(argument => argument.startsWith('--studio-site='))?.slice(14);
  if (site && location.hostname === '127.0.0.1') {
    contextBridge.exposeInMainWorld('studioDesktop', {
      site,
      command(action, value) {
        if (['list', 'personal', 'server', 'stop', 'computer', 'enroll', 'update', 'later'].includes(action)) {
          return ipcRenderer.invoke('studio:desktop', action, value);
        }
      },
      listen(callback) {
        const listener = (_event, state) => callback(state);
        ipcRenderer.on('studio:desktop-state', listener);
        return () => ipcRenderer.removeListener('studio:desktop-state', listener);
      },
    });
  }
  const server = process.argv.find(argument => argument.startsWith('--studio-server='))?.slice(16);
  if (server) contextBridge.exposeInMainWorld('studioServer', { host: server });
  contextBridge.exposeInMainWorld('studioAddons', {
    command(action, value) {
      if (['status', 'set', 'ready', 'list', 'package'].includes(action)) return ipcRenderer.invoke('studio:addons', action, value);
    },
  });
  contextBridge.exposeInMainWorld('studioDebug', {
    command(action, value) {
      if (['status', 'enable', 'disable', 'show', 'hide', 'connect', 'disconnect'].includes(action)) {
        return ipcRenderer.invoke('studio:debug', action, typeof value === 'string' ? value.slice(0, 128) : undefined);
      }
    },
  });
  if (process.platform === 'darwin' && globalThis.isSecureContext) contextBridge.exposeInMainWorld('studioVoice', {
    requestMicrophone: () => ipcRenderer.invoke('studio:microphone'),
    finish: () => ipcRenderer.invoke('studio:microphone-finished'),
  });
  contextBridge.exposeInMainWorld('studioBrowserAgent', {
    canOpen: true,
    command(action, value) {
      if (['connect', 'disconnect', 'status', 'open', 'trust-local', 'forget', 'grant', 'revoke', 'run'].includes(action)) {
        return ipcRenderer.invoke('studio:browser-agent', action, value);
      }
    },
  });
  contextBridge.exposeInMainWorld('studioBrowser', {
    listen(callback) {
      const listener = (_event, state) => callback(state);
      ipcRenderer.on('studio:browser-state', listener);
      return () => ipcRenderer.removeListener('studio:browser-state', listener);
    },
    command(name, value) {
      if (['start', 'new', 'select', 'remove', 'inspect', 'pick', 'unshare', 'open', 'stop', 'reload', 'back', 'forward', 'bounds', 'close'].includes(name)) {
        ipcRenderer.send('studio:browser', name, value);
      }
    },
  });
}
