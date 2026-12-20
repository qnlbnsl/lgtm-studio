// Connect exposes guest browser controls and microphone consent. No Personal, debug or Chrome access.
const { contextBridge, ipcRenderer } = require('electron');
if (process.isMainFrame && /^https?:$/.test(location.protocol)) {
  if (process.platform === 'darwin' && globalThis.isSecureContext) contextBridge.exposeInMainWorld('studioVoice', {
    requestMicrophone: () => ipcRenderer.invoke('studio:microphone'),
    finish: () => ipcRenderer.invoke('studio:microphone-finished'),
  });
  const server = process.argv?.find(argument => argument.startsWith('--studio-server='))?.slice(16);
  if (server) contextBridge.exposeInMainWorld('studioServer', { host: server });
  contextBridge.exposeInMainWorld('studioBrowserAgent', {
    canOpen: true, connected: true,
    command(action, value) {
      if (['status', 'open', 'forget', 'grant', 'revoke', 'run'].includes(action)) {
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
