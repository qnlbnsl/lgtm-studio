// Stand-in for Electron ipcRenderer. All rows and times are invented and fixed.
(() => {
  const variant = document.currentScript.dataset.state;
  const initial = [
    ['desktop', 'info', 'studio_start'],
    ['server', 'info', 'service_ready count=3'],
    ['runner', 'debug', 'work_poll count=0'],
    ['server', 'warn', 'service_retry attempt=1'],
    ['runner', 'error', 'service_error code=sample_failure'],
    ['desktop', 'info', 'workspace_open']
  ].map(([source, level, message], i) => ({source, level, message, time: `2026-12-01T09:00:0${i}.000Z`}));
  let rows = variant === 'waiting' ? [] : initial, revision = 1;
  let removed = variant === 'omitted' ? 24 : 0, calls = 0;
  window.desktopStandIn = { async invoke(channel, previous, clear) {
    if (channel !== 'studio:log-view') throw Error('Unknown stand-in request');
    if (clear) { rows = []; removed = 0; revision++; }
    // First supply entries, then reproduce the original preload's disconnected catch state.
    if (variant === 'disconnected' && calls++ > 0 && !clear) throw Error('Stand-in disconnect');
    return {revision, removed, rows: previous === revision ? undefined : rows.slice()};
  }};
  window.addEventListener('DOMContentLoaded', () => {
    const search = document.getElementById('search');
    if (variant === 'filtered' || variant === 'no-matches') {
      search.value = variant === 'filtered' ? 'service' : 'unmatched sample';
      search.dispatchEvent(new Event('input'));
    }
    // Stand-in initialization: refresh once after the first rows to expose disconnection immediately.
    if (variant === 'disconnected') setTimeout(() => {
      document.getElementById('pause').click();
      document.getElementById('pause').click();
    }, 0);
    if (variant === 'paused') setTimeout(() => document.getElementById('pause').click(), 0);
  });
})();
