// Only the local launch window gets this preload. No Electron API is exposed to the website.
const { ipcRenderer } = require('electron');

window.addEventListener('DOMContentLoaded', () => {
  const status = document.querySelector('footer');
  let markVisible = false;
  let pendingReady = false;
  function display(text, state) {
    status.querySelector('span').textContent = text;
    status.className = state;
  }
  window.addEventListener('mark-visible', () => {
    markVisible = true;
    if (pendingReady) display('Ready', 'ready');
  }, { once: true });
  ipcRenderer.on('status', (_event, text, state, debug) => {
    status.querySelector('b').hidden = !debug;
    pendingReady = state === 'ready' && !markVisible;
    if (!pendingReady) display(text, state);
  });
  window.addEventListener('keydown', (event) => {
    if (event.key === 'Escape') window.close();
  });
});
window.addEventListener('launch-complete', () => ipcRenderer.send('launch-complete'), { once: true });
