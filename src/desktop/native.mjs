// Desktop owns the native children and both loopback listeners. The Go server
// alone opens the database and its separate store of protected account secrets.
import { execFile, spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { existsSync, watchFile, unwatchFile } from 'node:fs';
import { lstat, mkdir, readFile, rename, unlink, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import { setTimeout as sleep } from 'node:timers/promises';
import { startHosting } from './hosting.mjs';
import { watch } from './work.mjs';
import { prepareWorker } from './windows-worker.mjs';

async function privateFile(path, limit) {
  const info = await lstat(path);
  if (!info.isFile() || info.size > limit ||
      (process.platform !== 'win32' && (info.uid !== process.getuid() || (info.mode & 0o077)))) {
    throw new Error('Studio needs a private file owned by this user.');
  }
  return readFile(path);
}

async function passwordFor(data, safeStorage) {
  const file = join(data, 'website.encrypted');
  try {
    if (!await safeStorage.isAsyncEncryptionAvailable() ||
        (process.platform === 'linux' && ['basic_text', 'unknown'].includes(safeStorage.getSelectedStorageBackend()))) {
      throw new Error();
    }
    let encrypted;
    try { encrypted = await privateFile(file, 16384); } catch (error) {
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
      maxBuffer: 65536 }, (error, output) => error ? reject(new Error(failure)) : resolve(output.trim()));
    child.stdin.on('error', () => {}); // The helper may exit before reading the pipe.
    child.stdin.end(input);
  });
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
    if (ready) return;
    try {
      if (JSON.parse(line).msg !== (server ? 'link_signing_key_loaded' : 'client_starting')) return;
      ready = true;
      started.resolve();
    } catch { /* Unrecognized output is private. */ }
  });
  if (server) {
    child.stderr.on('data', chunk => {
      if (/secret-tool/i.test(chunk)) {
        diagnostic = 'Install secret-tool and unlock the original desktop keyring to open local server secrets.';
      } else if (/keychain|key store|secret service|unlock|protected|keyring|original Windows account/i.test(chunk)) {
        diagnostic = 'Sign in with the original user account and unlock the system key store to open local server secrets.';
      } else if (/LGTM_CLIENT_DOWNLOADS/i.test(chunk)) {
        diagnostic = 'Studio is missing client installation files. Reinstall the complete desktop package.';
      } else if (/listen|already using/i.test(chunk)) {
        diagnostic = 'Another process is using the local Studio address or workspace.';
      }
    });
  } else child.stdout.resume();
  child.once('error', () => { diagnostic = 'The packaged Studio ' + kind + ' could not be launched.'; });
  const closed = new Promise(resolve => child.once('close', code => {
    if (!ready) started.reject(new Error(diagnostic));
    else if (!stopping) onExit('The local ' + kind + ' stopped unexpectedly.');
    resolve(code);
  }));
  return {
    started: started.promise,
    async stop() {
      stopping = true;
      child.stdin.end();
      const timer = setTimeout(() => child.kill('SIGKILL'), 20000);
      try { return await closed === 0; } finally { clearTimeout(timer); }
    },
  };
}

async function signIn(url, password, cookies, signal) {
  const reply = await fetch(new URL('/lgtm.v1.SessionService/SignIn', url), {
    method: 'POST', redirect: 'error', signal,
    headers: { origin: url.origin, 'content-type': 'application/json', 'connect-protocol-version': '1' },
    body: JSON.stringify({ password }),
  });
  const value = /^lgtm_session=([^;\s]+)/.exec(reply.headers.get('set-cookie'))?.[1];
  if (!reply.ok || !value || (await reply.json()).result !== 'SIGN_IN_RESULT_SIGNED_IN') {
    throw new Error('The local server could not sign in to the Studio website.');
  }
  // Only the HTTP-only session reaches Chromium. The password never enters a renderer.
  await cookies.set({ url: url.origin, name: 'lgtm_session', value, path: '/', httpOnly: true, sameSite: 'strict' });
  return (path, options) => {
    const target = new URL(path, url);
    if (target.origin !== url.origin) throw new Error('The desktop session belongs to the local website.');
    return fetch(target, {
      ...options, redirect: 'error', headers: { ...options.headers, origin: url.origin, cookie: 'lgtm_session=' + value },
    });
  };
}

async function enroll(settings, client, server, request, signal, worker) {
  const { clientDir } = settings;
  const identity = join(clientDir, 'identity.json');
  const pending = join(clientDir, 'approve-local');
  const address = server ? settings.serverURL.origin : settings.clientURL;
  if (worker ? !worker.enrolled : !existsSync(identity)) {
    const failure = 'Studio could not enroll this client. Check the server and invitation, then retry.';
    let token;
    if (server) {
      if (!existsSync(pending)) await writeFile(pending, '', { mode: 0o600, flag: 'wx' });
      token = await command(server, ['join-token', '--hosts-server'], signal, failure);
    } else {
      if (!settings.tokenFile) throw new Error('Choose an enrolled client folder or provide a private Studio invitation file.');
      token = (await privateFile(settings.tokenFile, 4098)).toString().trim();
    }
    if (!/^lgtm1_[A-Za-z0-9_-]+$/.test(token) || token.length > 4096) throw new Error(failure);
    await command(client, ['join', address, '-'], signal,
      worker ? 'The Linux worker could not enroll. Check Windows 11 mirrored networking and retry.' : failure,
      token + '\n', worker ? 120000 : 30000);
  }
  let saved;
  if (worker) saved = await worker.identity();
  else {
    try { saved = JSON.parse(await privateFile(identity, 4096)); } catch { /* Preserve a damaged identity. */ }
  }
  if (!saved?.machineId || saved.address !== address) {
    throw new Error('This client enrollment does not match the chosen server. Choose its original profile or enroll a separate client.');
  }
  // A crash after join, including one after the server committed approval, is retryable.
  if (server && existsSync(pending)) {
    const response = await request('/lgtm.v1.ClientService/ApproveClient', {
      method: 'POST', signal, headers: { 'content-type': 'application/json', 'connect-protocol-version': '1',
        'Lgtm-Request-Key': 'desktop-local-' + saved.machineId },
      body: JSON.stringify({ id: saved.machineId, name: 'This computer', runsAgents: true, runsTests: true }),
    });
    if (!response.ok) throw new Error('Studio could not approve its local client. Reopen Studio to retry.');
    await response.json();
    await unlink(pending);
  }
  return saved.machineId;
}

async function waitForClient(request, id, signal) {
  for (let attempt = 0; attempt < 120; attempt++) {
    const { all } = await watch(request, '/lgtm.v1.ClientService/WatchClients', {}, signal);
    if (all.clients?.some(client => client.id === id && client.state === 'CLIENT_STATE_ONLINE')) return;
    await sleep(250, undefined, { signal });
  }
  throw new Error('The local client did not connect to Studio. Check the saved enrollment.');
}

export async function startNative({ settings, safeStorage, cookies, env = process.env, signal, platform = process.platform, promptWorker,
  progress = () => {}, onExit = () => {}, setRole = () => {} }) {
  const { resources, data, clientDir, url, serverURL } = settings;
  const local = settings.profile === 'local';
  if (!local && settings.profile !== 'client') throw new Error('Expected a native Studio profile.');
  const clean = Object.fromEntries(Object.entries(env).filter(([key]) => !/^LGTM_/i.test(key)));
  const windowsWorker = local && platform === 'win32' && settings.role !== 'server';
  const program = (name, vars, prefix = []) => ({
    file: join(resources, 'bin', 'lgtm-' + name + (platform === 'win32' ? '.exe' : '')), prefix,
    options: { cwd: local ? data : clientDir, windowsHide: true, env: { ...clean, ...vars } },
  });
  const client = program('client', { LGTM_CLIENT_STATE_DIR: clientDir }, windowsWorker ? ['linux-worker'] : []);
  let role = settings.role;
  let worker, workerId;
  const failure = new AbortController();
  const startup = AbortSignal.any([failure.signal, AbortSignal.timeout((windowsWorker ? 30 : 8) * 60_000), ...(signal ? [signal] : [])]);
  let host, server, request, serverProcess, clientProcess, accessFile, closing, running = false;
  function exited(message) {
    if (!running) failure.abort(new Error(message));
    else if (!closing) onExit(message);
  }
  async function shutdown() {
    let ok = true;
    if (accessFile) unwatchFile(accessFile);
    if (clientProcess) {
      if (running) {
        try {
          await command(client, ['end-agents'], undefined, 'Studio could not stop some agents.');
        } catch { ok = false; }
      }
      if (!await clientProcess.stop()) ok = false;
    }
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
      const password = await passwordFor(data, safeStorage);
      startup.throwIfAborted();
      host = await startHosting({ resources, serverURL, webPort: Number(url.port) });
      const folder = join(data, 'server');
      server = program('server', { LGTM_SERVER_PROFILE: 'local', LGTM_DATA_FOLDER: folder,
        LGTM_LISTEN_ADDR: serverURL.host, LGTM_PUBLIC_URL: url.origin, LGTM_WEB_PASSWORD: password,
        LGTM_OPENPENCIL_URL: host.editorURL.origin, LGTM_CLIENT_DOWNLOADS: join(resources, 'client-downloads'),
        LGTM_DISPLAY_PORTS: '18890-18909' });
      progress('Starting the local server…');
      startup.throwIfAborted();
      serverProcess = launch('server', server, message => {
        void host.close();
        exited(message);
      });
      await waitStarted(serverProcess, startup);
      const health = await fetch(new URL('/healthz', url), { redirect: 'error', signal: startup });
      if (health.status !== 204) throw new Error('The local Studio server is unavailable.');
      progress('Signing in to the local website…');
      request = await signIn(url, password, cookies, startup);
      if (windowsWorker) {
        const run = (args, message) => {
          const setup = args[0] === 'setup';
          // Once consented, let Windows finish importing before honoring Quit.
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
        accessFile = join(folder, 'client-access');
        const refresh = () => setRole(existsSync(accessFile) ? 'both' : 'single');
        watchFile(accessFile, { interval: 1000, persistent: false }, refresh);
        refresh();
      }
    }
    if (role !== 'server') {
      progress('Connecting this computer to Studio…');
      await mkdir(clientDir, { recursive: true, mode: 0o700 });
      const id = await enroll(settings, client, server, request, startup, worker);
      if (worker) workerId = id;
      startup.throwIfAborted();
      clientProcess = launch('client', client, exited);
      await waitStarted(clientProcess, startup);
      if (local) await waitForClient(request, id, startup);
    }
    startup.throwIfAborted();
    running = true;
    return { stop, fetch: request, role, workerId };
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
