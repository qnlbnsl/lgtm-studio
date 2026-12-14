// Only the trusted Studio window gets a preload. Never expose IPC or its event.
const { contextBridge, ipcRenderer } = require('electron');
if (process.isMainFrame && /^https?:$/.test(location.protocol)) {
  contextBridge.exposeInMainWorld('studioDebug', {
    command(action, value) {
      if (['status', 'enable', 'disable', 'show', 'hide', 'connect', 'disconnect'].includes(action)) {
        return ipcRenderer.invoke('studio:debug', action, typeof value === 'string' ? value.slice(0, 128) : undefined);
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
      if (['open', 'stop', 'reload', 'back', 'forward', 'bounds', 'close'].includes(name)) {
        ipcRenderer.send('studio:browser', name, value);
      }
    },
  });
}
