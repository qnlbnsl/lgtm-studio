// Desktop owns the native children and both loopback listeners. The Go server
// alone opens the database and its separate store of protected account secrets.
import { execFile, spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { constants, existsSync, watchFile, unwatchFile } from 'node:fs';
import { lstat, mkdir, open, rename, unlink, writeFile } from 'node:fs/promises';
import { isAbsolute, join } from 'node:path';
import { createInterface } from 'node:readline';
import { setTimeout as sleep } from 'node:timers/promises';
import { startHosting } from './hosting.mjs';
import { startLocalChecks } from './local-checks.mjs';
import { checkContract } from './contract.mjs';
import { localSessions } from './local-sessions.mjs';
import { watch } from './work.mjs';
import { prepareWorker } from './windows-worker.mjs';

// Pass the exact handle to the bundled runner. Reopening the path to check
// its owner and grants would let a replacement file pass for the original.
async function windowsPrivate(file, resources) {
  if (!resources || !isAbsolute(resources)) return false;
  return new Promise(resolve => {
    const child = spawn(join(resources, 'bin', 'lgtm-runner.exe'), ['check-private-file'], {
      stdio: [file.fd, 'ignore', 'ignore'], windowsHide: true, signal: AbortSignal.timeout(10000), killSignal: 'SIGKILL',
      env: { SystemRoot: process.env.SystemRoot },
    });
    child.once('error', () => resolve(false));
    child.once('close', code => resolve(code === 0));
  });
}

export async function privateFile(path, limit, resources, platform = process.platform) {
  const invalid = new Error('Studio needs a private file owned by this user.');
  const before = await lstat(path, { bigint: true });
  if (!before.isFile()) throw invalid;
  const file = await open(path, constants.O_RDONLY | (constants.O_NOFOLLOW ?? 0) | (constants.O_NONBLOCK ?? 0));
  try {
    const info = await file.stat({ bigint: true });
    if (info.dev !== before.dev || info.ino !== before.ino || !info.isFile() || info.size > limit) throw invalid;
    if (platform === 'win32') {
      if (!await windowsPrivate(file, resources)) throw invalid;
    } else if (info.uid !== BigInt(process.getuid()) || (info.mode & 0o077n)) throw invalid;
    const data = Buffer.alloc(limit + 1);
    let size = 0;
    while (size <= limit) {
      const { bytesRead } = await file.read(data, size, data.length - size);
      if (!bytesRead) return data.subarray(0, size);
      size += bytesRead;
    }
    throw invalid;
  } finally { await file.close(); }
}

async function passwordFor(data, safeStorage, resources) {
  const file = join(data, 'website.encrypted');
  try {
    if (!await safeStorage.isAsyncEncryptionAvailable() ||
        (process.platform === 'linux' && ['basic_text', 'unknown'].includes(safeStorage.getSelectedStorageBackend()))) {
      throw new Error();
    }
    let encrypted;
    try { encrypted = await privateFile(file, 16384, resources); } catch (error) {
      if (error.code !== 'ENOENT' || existsSync(join(data, 'server'))) throw error;
    }
    if (encrypted) {
      const { result } = await safeStorage.decryptStringAsync(encrypted);
      if (!/^[a-f0-9]{64}$/.test(result)) throw new Error();
      return result;
    }
    const password = randomBytes(32).toString('hex');
    const temp = file + '.' + randomBytes(8).toString('hex');
    await writeFile(temp, await safeStorage.encryptStringAsync(password), { flag: 'wx', mode: 0o600 });
    await rename(temp, file);
    return password;
  } catch {
    throw new Error('Unlock the system key store to open the local Studio website. Restore its encrypted password if the file is missing or damaged.');
  }
}

// Never attach a helper's raw stderr, command arguments or token to a diagnostic.
function command(program, args, signal, failure, input = '', timeout = 30000) {
  signal?.throwIfAborted();
  return new Promise((resolve, reject) => {
    const child = execFile(program.file, [...program.prefix, ...args], { ...program.options, signal, timeout, killSignal: 'SIGKILL',
      maxBuffer: 65536 }, (error, output) => error ? reject(new Error(failure)) : resolve(output.toString().trim()));
    child.stdin.on('error', () => {}); // The helper may exit before reading the pipe.
    child.stdin.end(input);
  });
}

// Only these complete, fixed server diagnostics are safe to show verbatim.
const localDiagnostics = new Set([
  'The server could not access or verify its local secrets. Check permissions and restore the original protected data if needed.',
  'The protected signing key does not match this workspace. Restore its original local secrets before restarting.',
  'The server could not read or write the signing key fingerprint in SQLite.',
  'The server has not established its signing key yet.',
  "Unlock the operating system's secret store for this user and retry opening the local server secrets.",
  "To open local server secrets, install secret-tool and unlock the original user's Secret Service keyring, then retry.",
  "To open local server secrets, unlock the original user's login Keychain and retry.",
  'To open local server secrets, sign in with the original Windows account on this computer and retry.',
  'Use a private local data folder owned by the current user.',
]);

// The terminal that launched Personal receives only structured service events.
// Never forward raw stderr, child output, a path, or an arbitrary attribute.
function serviceLog(component, line) {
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
}

// A previously running listener must never be mistaken for the child we just
// launched. Wait for the child's own post-bind record before probing its port.
function launch(kind, program, onExit) {
  const server = kind === 'server';
  const { file, prefix, options } = program;
  const child = spawn(file, server ? [] : [...prefix, 'run'], {
    ...options, env: { ...options.env, LGTM_STOP_ON_STDIN_EOF: 'true' }, stdio: ['pipe', 'pipe', 'pipe'],
  });
  child.stdin.on('error', () => {});
  let diagnostic = 'The local ' + kind + ' could not start. Check the installation and saved profile.';
  let stopping = false;
  let ready = false;
  const started = Promise.withResolvers();
  const log = createInterface({ input: server ? child.stdout : child.stderr });
  log.on('line', line => {
    serviceLog(kind, line);
    if (ready) return;
    try {
      if (JSON.parse(line).msg !== (server ? 'link_signing_key_loaded' : 'runner_starting')) return;
      ready = true;
      started.resolve(undefined);
    } catch { /* Unrecognized output is private. */ }
  });
  if (server) {
    createInterface({ input: child.stderr }).on('line', line => {
      serviceLog(kind, line);
      if (localDiagnostics.has(line)) diagnostic = line;
      else if (localDiagnostics.has(diagnostic)) return;
      else if (/LGTM_RUNNER_DOWNLOADS/i.test(line)) {
        diagnostic = 'Studio is missing runner installation files. Reinstall the complete desktop package.';
      } else if (/listen|already using/i.test(line)) {
        diagnostic = 'Another process is using the local Studio address or workspace.';
      }
    });
  } else createInterface({ input: child.stdout }).on('line', line => serviceLog(kind, line));
  child.once('error', () => { diagnostic = 'The packaged Studio ' + kind + ' could not be launched.'; });
  let exited = false;
  // Descendants can keep the output pipes open after the child has exited.
  const finished = Promise.withResolvers();
  child.once('exit', code => {
    exited = true;
    finished.resolve(code);
    if (ready && !stopping) onExit('The local ' + kind + ' stopped unexpectedly.');
  });
  child.once('close', code => {
    if (!ready) started.reject(new Error(diagnostic));
    finished.resolve(code); // A failed spawn can close without an exit event.
  });
  return {
    started: started.promise,
    get ready() { return ready && !exited && !stopping; },
    // The Go server drains this pipe until EOF. Check it after each TCP
    // connection, before giving the HTTP runner a socket to write to.
    verify() {
      return new Promise((resolve, reject) => {
        if (!ready || exited || stopping || !child.stdin.writable) return reject(new Error('Server unavailable.'));
        child.stdin.write(' ', error => error ? reject(error) : resolve(undefined));
      });
    },
    async stop() {
      stopping = true;
      child.stdin.end();
      const timer = setTimeout(() => {
        try { child.kill('SIGKILL'); } catch { /* Shutdown is unconfirmed either way. */ }
        child.unref();
        finished.resolve(null);
      }, 20000);
      try { return await finished.promise === 0; }
      finally {
        clearTimeout(timer);
        child.stdin.destroy();
        child.stdout.destroy();
        child.stderr.destroy();
      }
    },
  };
}

async function enroll(settings, client, server, request, signal, worker, website) {
  const { runnerDir } = settings;
  const identity = join(runnerDir, 'identity.json');
  const pending = join(runnerDir, 'approve-local');
  const address = server ? settings.serverURL.origin : settings.runnerURL;
  if (worker ? !worker.enrolled : !existsSync(identity)) {
    const failure = 'Studio could not enroll this runner. Check the server and invitation, then retry.';
    let token;
    if (server) {
      if (!existsSync(pending)) await writeFile(pending, '', { mode: 0o600, flag: 'wx' });
      token = await command(server, ['join-token', '--hosts-server'], signal, failure);
    } else {
      if (!settings.token && !settings.tokenFile) throw new Error('Choose an enrolled runner folder or provide a private Studio invitation file.');
      token = settings.token ?? (await privateFile(settings.tokenFile, 4098, settings.resources)).toString().trim();
      let answer;
      try {
        const reply = await website(new URL('/lgtm.v1.SessionService/GetServer', settings.url), {
          method: 'POST', redirect: 'error', credentials: 'omit', signal: AbortSignal.any([signal, AbortSignal.timeout(30000)]),
          headers: { 'content-type': 'application/json', 'connect-protocol-version': '1' }, body: '{}',
        });
        if (!reply.ok) throw new Error(failure);
        answer = await reply.json();
      } catch { throw new Error(failure); }
      checkContract(answer);
    }
    if (!/^lgtm1_[A-Za-z0-9_-]+$/.test(token) || token.length > 4096) throw new Error(failure);
    await command(client, ['join', address, '-'], signal,
      worker ? 'The Linux worker could not enroll. Check Windows 11 mirrored networking and retry.' : failure,
      token + '\n', worker ? 120000 : 30000);
  }
  let saved;
  if (worker) saved = await worker.identity();
  else {
    try { saved = JSON.parse((await privateFile(identity, 4096, settings.resources)).toString()); } catch { /* Preserve a damaged identity. */ }
  }
  if (!saved?.machineId || saved.address !== address) {
    throw new Error('This runner enrollment does not match the chosen server. Choose its original profile or enroll a separate runner.');
  }
  // A crash after join, including one after the server committed approval, is retryable.
  if (server && existsSync(pending)) {
    const response = await request('/lgtm.v1.RunnerService/ApproveRunner', {
      method: 'POST', signal, headers: { 'content-type': 'application/json', 'connect-protocol-version': '1',
        'Lgtm-Request-Key': 'desktop-local-' + saved.machineId },
      body: JSON.stringify({ id: saved.machineId, name: 'This computer', runsAgents: true, runsTests: true }),
    });
    if (!response.ok) throw new Error('Studio could not approve its local runner. Reopen Studio to retry.');
    await response.json();
    await unlink(pending);
  }
  return saved.machineId;
}

/** The name and the identity of this computer, as its runner reports them when it joins. */
export async function readComputer({ resources, env = process.env, platform = process.platform, signal }) {
  const clean = Object.fromEntries(Object.entries(env).filter(([key]) => !/^LGTM_/i.test(key)));
  const runner = { file: join(resources, 'bin', 'lgtm-runner' + (platform === 'win32' ? '.exe' : '')), prefix: [],
    options: { windowsHide: true, env: clean } };
  const { hostName, hostKey } = JSON.parse(await command(runner, ['host'], signal, 'This computer has no identity of its own.'));
  if (typeof hostName !== 'string' || !/^[A-Za-z0-9+/]{43}=$/.test(hostKey)) throw new Error('This computer has no identity of its own.');
  return { hostName, hostKey };
}

/** The machine that a runner folder is enrolled as, or nothing. */
export async function enrolledMachine(runnerDir, resources) {
  try {
    const { machineId } = JSON.parse((await privateFile(join(runnerDir, 'identity.json'), 4096, resources)).toString());
    return typeof machineId === 'string' ? machineId : undefined;
  } catch { return undefined; }
}

async function waitForRunner(request, id, signal) {
  for (let attempt = 0; attempt < 120; attempt++) {
    const { all } = await watch(request, '/lgtm.v1.RunnerService/WatchRunners', {}, signal);
    if (all.runners?.some(client => client.id === id && client.state === 'RUNNER_STATE_ONLINE')) return;
    await sleep(250, undefined, { signal });
  }
  throw new Error('The local runner did not connect to Studio. Check the saved enrollment.');
}

export async function startNative({ website = fetch, connectivity, settings, safeStorage, cookies, env = process.env, signal, platform = process.platform, promptWorker,
  progress = (_step) => {}, onExit = (_message) => {}, setRole = (_role) => {} }) {
  const { resources, data, runnerDir, url, serverURL } = settings;
  const local = settings.profile === 'local';
  if (!local && settings.profile !== 'client') throw new Error('Expected a native Studio profile.');
  const clean = Object.fromEntries(Object.entries(env).filter(([key]) => !/^LGTM_/i.test(key)));
  const windowsWorker = local && platform === 'win32' && settings.role !== 'server';
  const program = (name, vars, prefix = []) => ({
    file: join(resources, 'bin', 'lgtm-' + name + (platform === 'win32' ? '.exe' : '')), prefix,
    options: { cwd: local ? data : runnerDir, windowsHide: true, env: { ...clean, ...vars } },
  });
  const client = program('runner', { LGTM_RUNNER_STATE_DIR: runnerDir }, windowsWorker ? ['linux-worker'] : []);
  let role = settings.role;
  let worker, workerId;
  const failure = new AbortController();
  const startup = AbortSignal.any([failure.signal, AbortSignal.timeout((windowsWorker ? 30 : 8) * 60_000), ...(signal ? [signal] : [])]);
  let host, server, sessions, request, serverProcess, runnerProcess, accessFile, closing, running = false;
  function exited(message) {
    if (!running) failure.abort(new Error(message));
    else if (!closing) onExit(message);
  }
  const checks = new AbortController();
  async function shutdown() {
    checks.abort();
    let ok = true;
    if (accessFile) unwatchFile(accessFile);
    if (runnerProcess) {
      if (running) {
        try {
          await command(client, ['end-agents'], undefined, 'Studio could not stop some agents.');
        } catch { ok = false; }
      }
      if (!await runnerProcess.stop()) ok = false;
    }
    if (sessions && !await sessions.stop()) ok = false;
    host?.disconnect();
    if (serverProcess && !await serverProcess.stop()) ok = false;
    await host?.close();
    if (running && !ok) throw new Error('Studio could not confirm a clean shutdown.');
  }
  const stop = () => closing ??= shutdown();
  try {
    startup.throwIfAborted();
    if (local) {
      progress('Opening the protected local workspace…');
      await mkdir(data, { recursive: true, mode: 0o700 });
      const password = await passwordFor(data, safeStorage, resources);
      startup.throwIfAborted();
      const localAuth = localSessions({ url, data, password, cookies });
      host = await startHosting({ resources, serverURL, webPort: Number(url.port),
        ready: () => serverProcess?.ready, verify: () => serverProcess.verify(), authorize: localAuth.authorize });
      sessions = localAuth;
      const folder = join(data, 'server');
      server = program('server', { LGTM_SERVER_PROFILE: 'local', LGTM_DATA_FOLDER: folder,
        LGTM_LISTEN_ADDR: serverURL.host, LGTM_PUBLIC_URL: url.origin, LGTM_WEB_PASSWORD: password,
        LGTM_OPENPENCIL_URL: host.editorURL.origin, LGTM_RUNNER_DOWNLOADS: join(resources, 'runner-downloads'),
        LGTM_DISPLAY_PORTS: '18890-18909' });
      progress('Starting the local server…');
      startup.throwIfAborted();
      serverProcess = launch('server', server, message => {
        host.disconnect();
        sessions.disconnected();
        exited(message);
      });
      await waitStarted(serverProcess, startup);
      const health = await fetch(new URL('/healthz', url), { redirect: 'error', signal: startup });
      if (health.status !== 204) throw new Error('The local Studio server is unavailable.');
      progress('Signing in to the local website…');
      await sessions.start(startup);
      request = sessions.request;
      if (windowsWorker) {
        const run = (args, message) => {
          const setup = args[0] === 'setup' || args[0] === 'upgrade';
          // Once consented, let Windows finish the import or update before honoring Quit.
          startup.throwIfAborted();
          return command(client, args, setup ? undefined : startup, message, '', setup ? 15 * 60_000 : 120000);
        };
        worker = await prepareWorker({ settings, prompt: promptWorker, run, progress, signal: startup });
        if (!worker) {
          role = 'server';
          setRole(role);
        }
      }
      if (role === 'single') {
        accessFile = join(folder, 'runner-access');
        const refresh = () => setRole(existsSync(accessFile) ? 'both' : 'single');
        watchFile(accessFile, { interval: 1000, persistent: false }, refresh);
        refresh();
      }
    }
    if (role !== 'server') {
      progress('Connecting this computer to Studio…');
      await mkdir(runnerDir, { recursive: true, mode: 0o700 });
      const id = await enroll(settings, client, server, request, startup, worker, website);
      if (worker) workerId = id;
      startup.throwIfAborted();
      runnerProcess = launch('runner', client, exited);
      await waitStarted(runnerProcess, startup);
      if (local) await waitForRunner(request, id, startup);
      if (local && role === 'single' && connectivity) {
        startLocalChecks({ ...connectivity, request, id, diagnostic: serviceLog,
          enabled: () => !existsSync(accessFile),
          signal: signal ? AbortSignal.any([signal, checks.signal]) : checks.signal });
      }
    }
    startup.throwIfAborted();
    running = true;
    return { stop, fetch: request, signIn: sessions?.signIn, role, workerId, editorURL: host?.editorURL };
  } catch (error) {
    await stop();
    if (startup.aborted) throw startup.reason;
    if (error.code === 'EADDRINUSE') throw new Error('The local Studio website port is busy. Stop the other installation before trying again.');
    throw error;
  }
}

async function waitStarted(child, signal) {
  const abort = Promise.withResolvers();
  const fail = () => abort.reject(signal.reason);
  signal.addEventListener('abort', fail, { once: true });
  try { await Promise.race([child.started, abort.promise]); }
  finally { signal.removeEventListener('abort', fail); }
}
