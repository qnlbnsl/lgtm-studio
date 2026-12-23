import { isIP } from 'node:net';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import { installDebugShipping } from './debug-shipping.mjs';

export function collectorAddress(raw) {
  if (typeof raw !== 'string' || raw.length > 80) return;
  const match = /^(?:\[([a-fA-F0-9:]+)\]|([0-9.]+)):(\d{1,5})$/.exec(raw.trim());
  if (!match || !Number(match[3]) || Number(match[3]) > 65535) return;
  const host = match[1] || match[2];
  if (!isIP(host)) return;
  if (match[1] ? !/^(::1$|f[cd][0-9a-f]{2}:)/i.test(host)
    : !/^(127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(host)) return;
  return raw.trim();
}

export function logBuffer() {
  let rows = [], bytes = 0, revision = 0, removed = 0;
  return {
    append(batch) {
      for (const row of batch) {
        rows.push(row);
        bytes += Buffer.byteLength(row.message);
        revision++;
        while (rows.length > 1000 || bytes > 1024 * 1024) {
          bytes -= Buffer.byteLength(rows.shift().message);
          removed++;
        }
      }
    },
    read(previous) { return { revision, removed, rows: previous === revision ? undefined : rows.slice() }; },
    clear() { rows = []; bytes = removed = 0; revision++; },
  };
}

// Keep structured event names and counts. Arbitrary fields can contain prompts,
// local paths, account data or headers that the desktop cannot classify.
export function serviceEvent(line) {
  try {
    const event = JSON.parse(line);
    if (typeof event.msg !== 'string' || !/^[a-z][a-z0-9_.-]{0,95}$/.test(event.msg)) return;
    const fields = ['status', 'count', 'duration_ms', 'elapsed_ms', 'attempt', 'exit_code']
      .filter(key => Number.isFinite(event[key])).map(key => key + '=' + event[key]);
    const labels = event.msg === 'sign_in_attempt_ended' ? ['harness', 'method', 'outcome', 'refusal_rule'] : ['code'];
    for (const key of labels) {
      if (typeof event[key] === 'string' && /^[a-z][a-z0-9_.-]{0,63}$/.test(event[key])) fields.push(key + '=' + event[key]);
    }
    const level = String(event.level).toLowerCase();
    return { message: [event.msg, ...fields].join(' '), level: ['warn', 'error', 'debug'].includes(level) ? level : 'info' };
  } catch { return; }
}

export function debugPanel({ app, session, BrowserWindow, dialog, settings, ownAddress, install = installDebugShipping }) {
  const buffer = logBuffer();
  let viewer, busy = false, missed = 0, lastAddress = '', pairingError = '';
  const onView = (rows, skipped) => { buffer.append(rows); missed = skipped; };
  // A refused pairing must not leave a previously working local viewer frozen.
  async function onPairingError(message) {
    busy = true;
    try {
      await change({ destination: '' });
      pairingError = message;
    } finally { busy = false; }
  }
  // A local login may precede enabling capture or changing collectors.
  const nativeSecrets = new Set();
  const options = { app, BrowserWindow, session, settings, onView, onPairingError, nativeSecrets };
  let shipping = install(options);
  const enabled = () => !!shipping.sessionID;
  const state = () => {
    const { status, error, drops } = shipping.status();
    return { enabled: enabled(), showing: !!viewer, busy, address: shipping.destination || lastAddress,
      remote: !!shipping.destination, status: error ? 'Unavailable' : enabled() ? status : 'Off',
      error: error || pairingError, drops, missed };
  };
  function hide() {
    if (viewer && !viewer.isDestroyed()) viewer.destroy();
    viewer = undefined;
  }
  async function show() {
    if (viewer) return viewer.focus();
    const win = new BrowserWindow({ title: 'Studio logs', width: 880, height: 560, minWidth: 360, minHeight: 320,
      autoHideMenuBar: true, show: false, webPreferences: { contextIsolation: true, sandbox: true, nodeIntegration: false,
        partition: 'studio-logs-' + randomUUID(), preload: join(import.meta.dirname, 'debug-view.cjs') } });
    viewer = win;
    win.once('closed', () => { if (viewer === win) viewer = undefined; });
    const host = win.webContents;
    host.setWindowOpenHandler(() => ({ action: 'deny' }));
    host.on('will-navigate', event => event.preventDefault());
    host.ipc.handle('studio:log-view', (event, previous, clear) => {
      if (viewer !== win || !enabled() || !event.senderFrame || event.senderFrame !== host.mainFrame) return;
      if (clear === true) buffer.clear();
      return { ...buffer.read(previous), ...state() };
    });
    try {
      await win.loadFile(join(import.meta.dirname, 'debug-view.html'));
      if (!win.isDestroyed()) win.show();
    } catch { hide(); throw Error('Log viewer unavailable'); }
  }

  async function change(config) {
    // Discard the previous queue immediately on opt-out or a destination change.
    await shipping.dispose(true);
    missed = 0;
    pairingError = '';
    if (!config) { hide(); buffer.clear(); }
    shipping = install({ ...options, argv: [], config });
    if (config) shipping.record('desktop', config.destination ? 'Remote logging started' : 'Local logging started');
  }
  function attach(win) {
    const host = win.webContents;
    host.ipc.handle('studio:debug', async (event, action, value) => {
      const trusted = () => !host.isDestroyed() && event.senderFrame && event.senderFrame === host.mainFrame && ownAddress(event.senderFrame.url);
      if (!trusted()) return;
      if (busy || action === 'status') return state();
      busy = true;
      let failure;
      try {
        if (action === 'enable' && !enabled()) {
          const answer = await dialog.showMessageBox(win, { type: 'question', message: 'Enable debug logging for this launch?',
            detail: 'Collect screened Studio console output, request status and local service events in memory. Logs may contain private information.',
            buttons: ['Cancel', 'Enable debug'], defaultId: 0, cancelId: 0 });
          if (answer.response === 1 && trusted()) await change({ destination: '' });
        } else if (action === 'disable') await change();
        else if (enabled()) {
          if (action === 'show') await show();
          if (action === 'hide') hide();
          if (action === 'disconnect' && shipping.destination) await change({ destination: '' });
          if (action === 'connect') {
            const destination = collectorAddress(value);
            if (!destination) failure = 'address';
            else {
              const file = await dialog.showOpenDialog(win, { title: 'Choose the Studio collector pairing file',
                properties: ['openFile'], filters: [{ name: 'Studio pairing file', extensions: ['json'] }] });
              if (!file.canceled && file.filePaths.length === 1 && trusted()) {
                const answer = await dialog.showMessageBox(win, { type: 'question', message: 'Send new Studio logs to ' + destination + '?',
                  detail: 'Only connect to a collector you trust. Logs can contain private information. Sending stops when you disconnect or quit Studio.',
                  buttons: ['Cancel', 'Send logs'], defaultId: 0, cancelId: 0 });
                if (answer.response === 1 && trusted()) {
                  lastAddress = destination;
                  await change({ destination, pairingFile: file.filePaths[0] });
                }
              }
            }
          }
        }
      } catch { failure = 'failed'; }
      finally { busy = false; }
      return { ...state(), failure };
    });
  }

  // Capture only Studio request metadata. Never include URLs, parameters,
  // headers or bodies. Guest browser sessions use a separate partition.
  app.whenReady().then(() => {
    const request = session.defaultSession.webRequest;
    function report({ url, method, statusCode, resourceType }) {
      if (!enabled() || !ownAddress(url)) return;
      const path = new URL(url).pathname;
      const rpc = /^\/lgtm\.[\w.]+Service\/[A-Za-z0-9_]+$/.test(path) ? path : resourceType;
      shipping.record('renderer', method + ' ' + rpc + ' · ' + (statusCode || 'failed'), !statusCode || statusCode >= 400 ? 'error' : 'info', 'console');
    }
    request.onCompleted(report);
    request.onErrorOccurred(report);
  });
  function registerSecret(value) {
    if (!value || nativeSecrets.has(value)) return;
    // Match the forwarder's limit. Keep an overflow marker so a new helper fails closed too.
    if (nativeSecrets.size > 4096) return;
    nativeSecrets.add(value);
    if (enabled()) shipping.register(value);
  }
  return { attach, release: win => shipping.release(win), registerSecret, service(kind, line, stream) {
    if (!enabled()) return;
    const event = serviceEvent(line);
    if (event) shipping.record(kind, event.message, event.level, stream);
  } };
}
