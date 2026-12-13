// Only the trusted Studio window gets a preload. Never expose IPC or its event.
const { contextBridge, ipcRenderer } = require('electron');
if (process.isMainFrame && /^https?:$/.test(location.protocol)) {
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
