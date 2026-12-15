// Connect exposes only the guest browser controls. No Personal, debug or Chrome access.
const { contextBridge, ipcRenderer } = require('electron');
if (process.isMainFrame && /^https?:$/.test(location.protocol)) {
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
