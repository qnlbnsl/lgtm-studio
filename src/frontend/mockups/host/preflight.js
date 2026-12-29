// Runs before any module can read the clock or browser storage.
(() => {
  const NativeDate = Date;
  // Only the immediately intended destination may wait for its first drawing.
  try {
    const mark = JSON.parse(sessionStorage.getItem('sample-navigation') || 'null');
    sessionStorage.removeItem('sample-navigation');
    if (mark?.url === location.href && Math.abs(NativeDate.now() - mark.time) < 10000) {
      const style = document.createElement('style');
      style.textContent = 'body{visibility:hidden!important}';
      document.head.append(style);
      let quiet, observer;
      const show = () => { style.remove(); clearTimeout(quiet); observer?.disconnect(); };
      // This deadline also releases a failed module or an unfinished sample.
      setTimeout(show, 3500);
      window.addEventListener('pageshow', event => { if (event.persisted) show(); });
      window.addEventListener('pagehide', show, { once: true });
      const watch = () => {
        const changed = () => {
          clearTimeout(quiet);
          if (document.querySelector('#app')?.childElementCount) quiet = setTimeout(show, 600);
        };
        observer = new MutationObserver(changed);
        observer.observe(document.body, { subtree: true, childList: true, attributes: true, characterData: true });
        changed();
      };
      document.addEventListener('DOMContentLoaded', watch, { once: true });
    }
  } catch { /* Direct openings and blocked storage remain visible. */ }
  const fixed = NativeDate.parse('2026-12-01T09:00:00Z');
  globalThis.Date = class extends NativeDate {
    constructor(...args) { super(...(args.length ? args : [fixed])); }
    static now() { return fixed; }
  };
  for (const key of ['localStorage', 'sessionStorage']) {
    try { const storage = window[key]; storage.setItem('__probe', '1'); storage.removeItem('__probe'); }
    catch {
      const map = new Map();
      Object.defineProperty(window, key, { configurable: true, value: {
        get length() { return map.size; }, key: i => [...map.keys()][i] ?? null,
        getItem: key => map.get(String(key)) ?? null, setItem: (key, value) => map.set(String(key), String(value)),
        removeItem: key => map.delete(String(key)), clear: () => map.clear(),
      } });
    }
  }
})();
