// Stand-in timing: capture queries and the interactive demo request the finished frame.
if (new URLSearchParams(window.location.search).get('still') === '1' || document.documentElement.dataset.still === 'true') {
  const matchMedia = window.matchMedia.bind(window);
  window.matchMedia = (query) => {
    const result = matchMedia(query);
    if (query === '(prefers-reduced-motion: reduce)') {
      Object.defineProperty(result, 'matches', { value: true });
    }
    return result;
  };
}

// Stand-in for Electron ipcRenderer: fixed startup status, no desktop access.
const statusHandlers = [];
window.desktopStandIn = {
  on(channel, handler) {
    statusHandlers.push(handler);
    const deliver = () => {
      const state = document.body.dataset.state;
      handler({}, state === 'ready' ? 'Ready' : 'Starting Studio', state === 'ready' ? 'ready' : '', state === 'debug');
    };
    if (document.readyState === 'loading') window.addEventListener('DOMContentLoaded', deliver);
    else deliver();
  },
  // Demo only: deliver a later status through the retained preload handler.
  setStatus(state) {
    document.body.dataset.state = state;
    for (const handler of statusHandlers) {
      handler({}, state === 'ready' ? 'Ready' : 'Starting Studio', state === 'ready' ? 'ready' : '', state === 'debug');
    }
  },
  send(channel) { document.body.dataset.bridgeEvent = channel; }
};
