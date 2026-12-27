import { randomUUID } from 'node:crypto';
import { join } from 'node:path';

// Never forward raw stderr, child output, a path, or an arbitrary attribute.
export function serviceLog(component, line) {
  if (!['server', 'runner', 'desktop'].includes(component)) return;
  let event;
  try { event = JSON.parse(line); } catch { return; }
  if (typeof event?.msg !== 'string') return;
  const level = typeof event.level === 'string' && ['warn', 'error', 'debug'].includes(event.level.toLowerCase())
    ? event.level.toLowerCase() : 'info';
  const named = /^[a-z][a-z0-9_.-]{0,95}$/.test(event.msg);
  if (!named && level !== 'warn' && level !== 'error') return;
  const record = { component, level, msg: named ? event.msg : 'service_' + level };
  if (typeof event.code === 'string' && /^[a-z][a-z0-9_.-]{0,63}$/.test(event.code)) record.code = event.code;
  for (const key of ['status', 'count', 'duration_ms', 'elapsed_ms', 'attempt', 'exit_code']) {
    if (Number.isFinite(event[key])) record[key] = event[key];
  }
  console.error(JSON.stringify(record));
  return record;
}

// One history per app launch, including events before the first window opens.
// Each message has a bounded event name, code and fixed set of numeric fields.
export function personalLogs(BrowserWindow) {
  const rows = [];
  let viewer, removed = 0, revision = 0;

  function record(component, line) {
    const event = serviceLog(component, line);
    if (!event) return;
    const { msg, level, component: source, ...fields } = event;
    const message = [msg, ...Object.entries(fields).map(([key, value]) => key + '=' + value)].join(' ');
    rows.push({ time: new Date().toISOString(), source, level, message });
    if (rows.length > 1000) {
      rows.shift();
      removed++;
    }
    revision++;
  }

  async function show() {
    if (viewer && !viewer.isDestroyed()) {
      if (viewer.isMinimized()) viewer.restore();
      viewer.show();
      viewer.focus();
      return viewer;
    }
    const win = new BrowserWindow({ title: 'Personal logs', width: 880, height: 560, minWidth: 360, minHeight: 320,
      autoHideMenuBar: true, show: false, webPreferences: { contextIsolation: true, sandbox: true, nodeIntegration: false,
        devTools: false, partition: 'studio-logs-' + randomUUID(), preload: join(import.meta.dirname, 'service-logs.cjs') } });
    viewer = win;
    win.once('closed', () => { if (viewer === win) viewer = undefined; });
    const host = win.webContents;
    host.setWindowOpenHandler(() => ({ action: 'deny' }));
    host.on('will-navigate', event => event.preventDefault());
    host.ipc.handle('studio:log-view', (event, previous, clear) => {
      if (viewer !== win || !event.senderFrame || event.senderFrame !== host.mainFrame) return;
      if (clear === true) {
        rows.length = removed = 0;
        revision++;
      }
      return { revision, removed, rows: previous === revision ? undefined : rows.slice() };
    });
    try {
      await win.loadFile(join(import.meta.dirname, 'service-logs.html'));
      if (!win.isDestroyed()) win.show();
      return win;
    } catch {
      if (!win.isDestroyed()) win.destroy();
      throw Error('Personal logs unavailable');
    }
  }
  return { record, show };
}
