// The Go helper owns screening for both the local viewer and remote delivery.
import { join } from 'node:path';
import { spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { isIP } from 'node:net';
import { fileURLToPath } from 'node:url';
import { StringDecoder } from 'node:string_decoder';

const INPUT_LIMIT = 256 * 1024;
const id = () => randomBytes(16).toString('hex');
const admittedAt = Symbol('debug input admission');

export function parseDebugArgs(argv, env = {}) {
  const flags = argv.filter(x => x === '--debug' || x.startsWith('--debug='));
  if (!flags.length) return null;
  if (flags.length !== 1) throw new Error('duplicate debug destination flags');
  const value = (name, fallback = '') => {
    const matches = argv.filter(x => x.startsWith(name + '='));
    if (matches.length > 1) throw new Error('duplicate ' + name);
    return matches[0]?.slice(name.length + 1) || fallback;
  };
  let destination = flags[0].slice('--debug='.length);
  if (flags[0] === '--debug') {
    const host = value('--debug-host'), port = value('--debug-port');
    if (!host || !port) throw new Error('debug destination host and port are required');
    destination = `${host}:${port}`;
  }
  const match = /^(\[[\da-fA-F:.]+\]|[a-zA-Z\d.-]+):(\d+)$/.exec(destination);
  if (!match || !match[1]) throw new Error('invalid debug destination host');
  const port = Number(match[2]);
  if (port < 1 || port > 65535) throw new Error('invalid debug destination port');
  const host = match[1].replace(/^\[|\]$/g, '');
  const publicAllowed = argv.includes('--debug-allow-public');
  if (isIP(host)) {
    const v4 = host.split('.').map(Number);
    const privateAddress = host === '::1' || /^(fc|fd)/i.test(host) || v4.length === 4 && (v4[0] === 127 || v4[0] === 10 || v4[0] === 192 && v4[1] === 168 || v4[0] === 172 && v4[1] >= 16 && v4[1] <= 31);
    if (/^(0\.|169\.254\.|22[4-9]\.|2[3-5]\d\.|::($|ffff:)|fe[89ab])/i.test(host) || !privateAddress && !publicAllowed) throw new Error('debug destination policy rejected public or unsafe host');
  }
  const pin = value('--debug-pin', env.LGTM_DEBUG_PIN);
  if (!/^sha256\/[A-Za-z\d+/]{43}=$/.test(pin)) throw new Error('invalid debug certificate pin');
  const credentialFile = value('--debug-credential-file', env.LGTM_DEBUG_CREDENTIAL_FILE);
  if (!credentialFile) throw new Error('debug credential file is required');
  const session = value('--debug-session');
  if (session && !/^[a-f\d]{32}$/.test(session)) throw new Error('invalid debug session');
  return Object.freeze({ destination, pin, credentialFile, publicAllowed, session });
}

// Credits include pipe bytes and the helper's undecided suffix. Until the helper
// reports consumption, pending chunks continue to consume credits. A conservative
// 64-kibibyte suffix reservation leaves less than 256 kibibytes per source.
export function boundedInput(pipe, generation) {
  const sent = [0, 0], consumed = [0, 0];
  let revoked = false, writable = true, losses = 0, lossBytes = 0;
  let totalLosses = 0, totalLossBytes = 0;
  const lose = (chunks, bytes) => { losses += chunks; lossBytes += bytes; totalLosses += chunks; totalLossBytes += bytes; };
  const frames = [[], []]; // At least the encoded-frame overhead bounds these lists.
  const metadataBytes = source => frames[source].length * 64;
  pipe.on?.('drain', () => { writable = true; });
  return {
    send(frame, reserved = 0) {
      const source = frame.component === 'renderer' ? 1 : 0;
      const byteLength = Buffer.byteLength(frame.message || '');
      if (revoked || pipe.destroyed || byteLength > 128 * 1024) {
        lose(1, byteLength); return false;
      }
      const encoded = JSON.stringify({ ...frame, message: undefined, messageBase64: frame.message === undefined ? undefined : Buffer.from(frame.message, 'utf8').toString('base64'), generation, inputDrops: losses + (frame.inputDrops || 0), inputDropBytes: lossBytes + (frame.inputDropBytes || 0) }) + '\n';
      const size = Buffer.byteLength(encoded);
      if (sent[source] - consumed[source] + reserved + size + metadataBytes(source) + 64 + 64 * 1024 > INPUT_LIMIT || (pipe.writableLength || 0) + size > 2 * (INPUT_LIMIT - 64 * 1024)) {
        lose(1, byteLength); return false;
      }
      sent[source] += size; frames[source].push({end:sent[source],at:performance.now()}); losses = lossBytes = 0;
      writable = pipe.write(encoded);
      return true;
    },
    consume(values) { for (let i = 0; i < 2; i++) { consumed[i] = Math.min(sent[i], values[i] || 0); while(frames[i].length && frames[i][0].end <= consumed[i]) frames[i].shift(); } writable = !pipe.writableNeedDrain; },
    pending: () => sent.map((n, i) => n - consumed[i] + metadataBytes(i) + 64 * 1024),
    expired: () => frames.some(source => source.length && performance.now()-source[0].at >= 59000),
    revoke() { revoked = true; },
    bufferedBytes: () => sent.reduce((n,value,i)=>n+value-consumed[i],0),
    losses: () => ({ chunks: totalLosses, bytes: totalLossBytes }),
    noteLoss: lose,
    flushLoss() { if (losses && !revoked && writable && !pipe.destroyed) this.send({}); },
  };
}

// Settings can install the shipping again, and a released window stays released.
const released = new WeakSet();

export function installDebugShipping({ app, BrowserWindow, session, settings = {}, argv = process.argv, env = process.env, spawnHelper = spawn, config: requested, nativeSecrets = [], onView, onPairingError }) {
  // The desktop normally owns the lock before installing the optional helper.
  if (!app.hasSingleInstanceLock?.() && app.requestSingleInstanceLock && !app.requestSingleInstanceLock()) { app.exit(0);return () => {}; }
  const windows = new Map();
  let config, error = '', helper, input, status = 'Connecting', stats = {}, disposed = false;
  let secondary = false;
  try { config = requested ?? parseDebugArgs(argv, env); } catch (e) { error = e.message; }
  const sessionID=config?(config.session || id()):undefined,generation=config?id():undefined,mainProcess=config?id():undefined;
  const state = () => {
    if (!config && !error) return 'Debug off' + (secondary ? ' — Relaunch required to change debug arguments' : '');
    const dropped = stats.Drops || {};
    const inputLoss = Math.max(0, (stats.InputChunks || 0) - (stats.ReportedInputChunks || 0)) + (input?.losses().chunks || 0) + earlyDrops;
    const inputByteLoss=Math.max(0,(stats.InputDropBytes||0)-(stats.ReportedInputBytes||0))+(input?.losses().bytes||0)+earlyDropBytes;
    const buffered=(stats.Bytes||0)+(input?.bufferedBytes()||0)+earlyBytes[0]+earlyBytes[1];
    const totals = Object.values(dropped).reduce((n, x) => ({ fragments: n.fragments + (x.Fragments || x.fragments || 0), bytes: n.bytes + (x.Bytes || x.bytes || 0) }), { fragments: 0, bytes: 0 });
    return `${error ? 'Debug unavailable' : 'Debug on'} ${config?.destination || ''} session ${sessionID || ''} — ${error || status} — ${buffered} buffered bytes — ${totals.fragments} dropped fragments, ${totals.bytes} dropped bytes — ${inputLoss} input chunks and ${inputByteLoss} input bytes lost — best effort; external sources: explicitly attached by their own launch settings` + (secondary ? ' — Relaunch required to change debug arguments' : '');
  };
  const update = () => {
    if (disposed) return;
    const title = requested && config ? `LGTM Studio — Debug · ${config.destination || 'Local'} · ${error ? 'Unavailable' : status}` : `LGTM Studio — ${state()}`;
    for (const win of windows.keys()) if (!win.isDestroyed()) win.setTitle(title);
  };
  const listeners = [], detachers = new WeakMap();
  const listen = (object, name, fn, group = listeners) => { object.on(name, fn); group.push(() => object.removeListener(name, fn)); };
  listen(app, 'second-instance', () => { secondary = true; update(); });
  const capture = (component, processID, message, level, stream) => {
    if (disposed) return;
    // A logical event has one identifier, even when admission fails. Long source
    // writes are admitted as chunks without waiting for a pipe or acknowledgement.
    const messageID = id();
    const text = typeof message === 'string' ? message : String(message);
    if (Buffer.byteLength(text) > 128 * 1024) {
      sendFrame({ component, process: processID, messageId: messageID, message: text, final: true, level, stream });
      return;
    }
    sendFrame({ component, process: processID, messageId: messageID, chunk: 0, message: text, final: true, level, stream });
  };
  // Raw standard-stream writes are one source stream, preserving a split secret.
  let stdoutChunk = 0, stderrChunk = 0;
  let stdoutMessage = id(), stderrMessage = id();
  const originals = [];
  let captureReady = false;
  const early = [[], []], earlyBytes = [0, 0];
  let earlyDrops = 0, earlyDropBytes = 0;
  const earlySize = frame => Buffer.byteLength(JSON.stringify({ ...frame, message: undefined, messageBase64: frame.message === undefined ? undefined : Buffer.from(frame.message, 'utf8').toString('base64') })) + 256;
  const expireEarly = () => {
    if (!early.some(source => source.length && performance.now() - source[0][admittedAt] >= 59000)) return;
    for (let i=0;i<2;i++) {
      for (const frame of early[i]) { earlyDrops++;earlyDropBytes+=Buffer.byteLength(frame.message||''); }
      early[i].length=0;earlyBytes[i]=0;
    }
    if (input) { input.noteLoss(earlyDrops,earlyDropBytes);earlyDrops=earlyDropBytes=0;input.revoke(); }
    error='forwarder startup input expired';helper?.kill('SIGKILL');
  };
  const sendFrame = frame => {
    if (disposed) return false;
    if (error) { if(input)input.noteLoss(1,Buffer.byteLength(frame.message||''));else {earlyDrops++;earlyDropBytes+=Buffer.byteLength(frame.message||'');}return false; }
    if (frame.message !== undefined && !frame.capturedNs) frame.capturedNs=process.hrtime.bigint().toString();
    if (captureReady && input) return input.send(frame);
    frame[admittedAt]=performance.now();
    const source = frame.component === 'renderer' ? 1 : 0;
    const size = earlySize(frame);
    if (Buffer.byteLength(frame.message || '') > 128 * 1024 || earlyBytes[source] + size + 64 * 1024 > INPUT_LIMIT) { earlyDrops++; earlyDropBytes += Buffer.byteLength(frame.message || ''); return false; }
    early[source].push(frame); earlyBytes[source] += size; return true;
  };
  const flushEarly = () => {
    expireEarly();
    if (error) return;
    captureReady = true;
    input.noteLoss(earlyDrops, earlyDropBytes);
    for (let i = 0; i < 2; i++) { while (early[i].length) { const frame=early[i].shift(); earlyBytes[i]-=earlySize(frame);input.send(frame,earlyBytes[i]); } earlyBytes[i] = 0; }
    input.flushLoss();
    earlyDrops = earlyDropBytes = 0;
  };

  const setup = () => {
    if (!config || error || disposed) return;
    const name = 'lgtm-log-forwarder' + (process.platform === 'win32' ? '.exe' : '');
    const executable = app.isPackaged ? join(process.resourcesPath, 'bin', name) :
      env.LGTM_DEBUG_FORWARDER || (env.LGTM_DESKTOP_RESOURCES ? join(env.LGTM_DESKTOP_RESOURCES, 'bin', name) :
        fileURLToPath(new URL('./.debug-bin/' + name, import.meta.url)));
    const args = ['--session', sessionID, '--generation', generation];
    if (onView) args.push('--view');
    if (config.destination) {
      args.push('--destination', config.destination);
      if (config.pairingFile) args.push('--pairing-file', config.pairingFile);
      else args.push('--pin', config.pin, '--credential-file', config.credentialFile);
    }
    if (config.publicAllowed) args.push('--allow-public');
    if (settings.passwordFile) args.push('--secret-file', settings.passwordFile);
    try {
      helper = spawnHelper(executable, args, { stdio: ['pipe', 'pipe', 'pipe'], windowsHide: true });
      input = boundedInput(helper.stdin, generation);
      let buffer = '';
      helper.stdout.setEncoding('utf8');
      helper.stdout.on('data', data => {
        buffer += data;
        if (buffer.length > (onView ? 2 * 1024 * 1024 : 16384)) { error = 'invalid forwarder status'; helper.kill(); update(); return; }
        let end;
        while ((end = buffer.indexOf('\n')) >= 0) {
          const line = buffer.slice(0, end); buffer = buffer.slice(end + 1);
          try {
            const value = JSON.parse(line);
            status = value.state;
            stats = value.stats;
            input.consume(value.consumed);
            input.flushLoss();
            if (value.error && value.state === 'Unavailable') {
              error = value.error;
              if (config.pairingFile && !disposed && error === 'certificate pin mismatch') {
                void onPairingError?.('The certificate does not match the pairing file. Logging continues locally.');
              }
            }
            if (!disposed) onView?.(value.view || [], value.skipped || 0);
            update();
          } catch { error = 'invalid forwarder status'; update(); }
        }
      });
      let helperError = '';
      helper.stderr.setEncoding('utf8');
      helper.stderr.on('data', data => { helperError = (helperError + data).slice(0, 1024); });
      helper.on('error', () => { error = app.isPackaged ? 'The debug helper is missing. Reinstall Studio.' : 'The debug helper is missing. Launch with npm run start-debug.'; update(); });
      helper.on('exit', code => {
        if (disposed) return;
        if (config.pairingFile && onPairingError) {
          void onPairingError('Remote logging stopped. Check the collector address and the private pairing file. Logging continues locally.');
          return;
        }
        if (!error) error = helperError.trim() || `forwarder exited (${code})`;
        update();
      });
      helper.stdin.on('error', () => { error = 'forwarder input unavailable'; update(); });
      for (const value of nativeSecrets) {
        register(value);
        if (error) return;
      }
      const cookies = session?.defaultSession?.cookies;
      // Electron's cookie notification precedes page callbacks that can log the
      // new cookie. The page never receives the secret registry or a bridge.
      if (cookies) {
        cookies.get({}).then(values => { for (const cookie of values) register(cookie.value); flushEarly(); }).catch(() => { error = 'cookie screening unavailable'; input.revoke(); helper.kill(); update(); });
        listen(cookies, 'changed', (_event, cookie, _cause, removed) => { if (!removed) register(cookie.value); });
      } else { flushEarly(); }
    } catch { error = 'forwarder setup failed'; update(); }
  };
  if (config && !error) {
      for (const [stream, channel] of [[process.stdout, 'stdout'], [process.stderr, 'stderr']]) {
        const original = stream.write;
        const decoder = new StringDecoder('utf8');
        stream.write = function (chunk, encoding, callback) {
          if (!disposed) {
            const isOut = channel === 'stdout';
            const sequence = isOut ? stdoutChunk++ : stderrChunk++;
            const text = Buffer.isBuffer(chunk) ? decoder.write(chunk) : String(chunk);
            const final = text.endsWith('\n');
            const accepted = sendFrame({ component: 'desktop', process: mainProcess, messageId: isOut ? stdoutMessage : stderrMessage, chunk: sequence, message: text, final, level: isOut ? 'info' : 'error', stream: channel });
            if (final || !accepted) { if (isOut) { stdoutMessage=id(); stdoutChunk=0; } else { stderrMessage=id();stderrChunk=0; } }
          }
          return original.call(this, chunk, encoding, callback);
        };
        originals.push(() => { stream.write = original; });
      }
      listen(process, 'uncaughtExceptionMonitor', exception => capture('desktop', mainProcess, exception.stack || String(exception), 'error', 'runtime_error'));

  }
  const register = value => {
    if (!input || !value) return;
    if (!input.send({ secrets: [value] })) { error = 'secret registration input full'; input.revoke(); helper?.kill(); update(); }
  };
  // The window is created immediately. Helper setup and resolution run later.
  if (config) app.whenReady().then(() => setImmediate(setup));
  const attach = win => {
    if (released.has(win)) return;
    const cleanup = [];
    const track = (object, name, fn) => listen(object, name, fn, cleanup);
    const detach = () => {
      windows.delete(win);
      for (const remove of cleanup) remove();
      listeners.splice(listeners.indexOf(detach), 1);
    };
    const contents = win.webContents;
    if (contents.session && contents.session !== session?.defaultSession) return;
    listeners.push(detach);
    detachers.set(win, detach);
    let rendererProcess = id();
    windows.set(win, rendererProcess);
    if (config && !requested) {
      const load = win.loadURL;
      cleanup.push(() => { if (!win.isDestroyed()) win.loadURL = load; });
      win.loadURL = function(address, options) { return load.call(this, url(address).href, options); };
    }
    track(contents, 'page-title-updated', event => { event.preventDefault(); update(); });
    track(contents, 'did-finish-load', () => {
      if(config && !error && settings.passwordFile && !sendFrame({secretFile:settings.passwordFile})) {
        error='password screening input full';input?.revoke();helper?.kill();
      }
      update();
    });
    track(contents, 'render-process-gone', () => { rendererProcess = id(); recentErrors.length = 0; windows.set(win, rendererProcess); update(); });
    const recentErrors = [];
    if (config && !error) track(contents, 'console-message', details => {
      if (details.frame && details.frame !== contents.mainFrame) return;
      const firstLine = details.message.split('\n', 1)[0].slice(0, 512);
      if (firstLine.startsWith('Uncaught ')) {
        const normal = firstLine.replace(/^Uncaught (?:\(in promise\) )?/, '');
        const duplicate=recentErrors.findIndex(x => performance.now()-x.at<50 && (x.text===normal || x.text==='Unhandled rejection: '+normal));if(duplicate>=0){recentErrors.splice(duplicate,1);return;}
      } else if (details.level === 'error') {
        recentErrors.push({text:firstLine,at:performance.now()}); if (recentErrors.length > 16) recentErrors.shift();
      }
      capture('renderer', rendererProcess, details.message, details.level === 'warning' ? 'warn' : details.level, 'console');
    });
    track(win, 'closed', detach);
    update();
  };
  listen(app, 'browser-window-created', (_event, win) => attach(win));
  if (app.isReady?.()) for (const win of BrowserWindow.getAllWindows()) attach(win);
  const watchdog = config ? setInterval(() => {
    if (disposed) return;
    expireEarly();
    if (input?.expired()) { error='forwarder input expired';input.revoke();helper?.kill('SIGKILL'); }
    else if (input?.losses().chunks) status='Dropping records';
    update();
  },200) : null;
  watchdog?.unref();
  let quitPending = false;
  listen(app, 'before-quit', event => {
    if (event.defaultPrevented || !helper || disposed || quitPending) return;
    event.preventDefault(); quitPending = true;
    dispose().finally(() => app.quit());
  });
  async function dispose(discard = false) {
    if (disposed) return;
    disposed = true;
    if (watchdog) clearInterval(watchdog);
    for (const restore of originals) restore();
    for (const remove of [...listeners]) remove();
    if (!helper) return;
    input?.revoke();
    if (helper.exitCode != null || helper.signalCode != null || !helper.pid && helper.stdin.destroyed) return;
    if (discard) helper.kill('SIGKILL');
    helper.stdin.end();
    await new Promise(resolve => {
      const timer = setTimeout(() => { helper.kill('SIGKILL'); resolve(); }, 1850);
      helper.once('exit', () => { clearTimeout(timer); resolve(); });
    });
  }
  // Preserve the display flag for the original command-line launcher.
  const url = value => { const result = new URL(value); if (config) result.searchParams.set('lgtmDesktopDebug', 'on'); return result; };
  const processes = { desktop: mainProcess, server: id(), client: id(), renderer: id() };
  return Object.assign(dispose, { dispose,
    // A window that shows another site keeps its own title, and nothing of it is recorded.
    release(win) { released.add(win); if (windows.has(win)) { detachers.get(win)(); } }, state, url, sessionID, register,
    destination: config?.destination || '',
    status: () => ({ status, error, drops: Object.values(stats.Drops || {}).reduce((n, d) => n + d.fragments, 0) + (input?.losses().chunks || 0) }),
    record(component, message, level = 'info', stream = 'stdout') {
      if (config && !error) capture(component, processes[component], message, level, stream);
    },
  });
}
