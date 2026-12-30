import { execFile, spawn } from 'node:child_process';
import { checkContract } from './contract.mjs';
import { createInterface } from 'node:readline';
import { readFile, unlink } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { join } from 'node:path';
import { request } from 'node:https';
import { X509Certificate } from 'node:crypto';
import { refusedFolder } from './refused-folder.mjs';
import { approveRunner, getServer, signIn } from './calls.mjs';

export const localWebsite = 'https://127.0.0.1:18878';

// The website decides whether Home or onboarding is due after the server syncs.
export function desktopURL(configured) {
  return new URL(configured || localWebsite);
}

// Docker output can include credentials and signed download URLs. Only show recognized causes.
function startupFailure(step, output, code, signal, runnerDir) {
  /** @type {[RegExp, string][]} */
  const causes = [
    [/editor archive failed its checksum check/i, 'The downloaded editor archive failed its checksum check.'],
    [/This desktop has no packaged runner/, 'This computer has no packaged Studio runner.'],
    [/docker: command not found|docker: not found/i, 'The launcher could not find the Docker command.'],
    [/cannot connect to the docker daemon|failed to connect to the docker API|permission denied.*docker\.sock|dial unix [^\n]*docker\.sock[^\n]*(?:no such file|connection refused|permission denied)/i, 'Studio could not connect to the Docker engine.'],
    [/unknown flag: --policy/i, 'The installed Docker Compose does not support the image pull policy.'],
    [/is not a docker command|unknown command: docker compose/i, 'The Docker Compose command is unavailable.'],
    [/error (getting|saving) credentials|credential.*executable file not found/i, 'Docker could not open its configured credential helper.'],
    [/toomanyrequests|too many requests|pull rate limit/i, 'The container registry rate-limited the download.'],
    [/unauthorized|pull access denied|authentication required/i, 'The container registry refused authentication.'],
    [/no matching manifest|does not match the specified platform/i, 'Docker found no image for its selected platform.'],
    [/manifest unknown|manifest.*not found/i, 'The container registry could not find the requested image manifest.'],
    [/cannot overwrite digest/i, 'Docker reported a conflicting image in its local cache.'],
    [/no space left on device/i, 'Docker ran out of storage.'],
    [/mounts denied|is not shared from the host/i, 'Docker Desktop refused to share a required folder.'],
    [/bind source path does not exist|error while creating mount source path/i, 'Docker could not mount a required file or folder from this computer.'],
    [/operation not permitted|permission denied|read-only file system/i, 'A required file or folder could not be accessed with its required permissions.'],
    [/postgresql reconciliation failed/i, 'PostgreSQL did not accept the initialization or connection check.'],
    [/restore the matching PostgreSQL password files/i, 'The saved database and its password files do not match.'],
    [/seal key (missing|invalid)/i, 'The saved vault and its seal key do not match.'],
    [/port is already allocated|address already in use/i, 'A desktop port is already in use.'],
    [/certificate signed by unknown authority|x509:/i, 'Docker could not verify a TLS certificate.'],
    [/failed to (fetch|resolve|download)|network is unreachable|no such host|timeout|timed out|proxyconnect|connection reset/i, 'The network request failed.'],
    [/packaged desktop images are missing/i, 'Install the matching local images for this desktop release.'],
  ];
  const cause = refusedFolder(output, runnerDir) || causes.find(([pattern]) => pattern.test(output))?.[1] || 'The startup command failed.';
  const summary = `Studio stopped while ${step}. ${cause} ${exitDetail(code, signal)}`;
  // Never print the raw Docker output, which can contain credentials.
  console.error(summary);
  const retry = step === 'checking the PostgreSQL image'
    ? '\nFrom the repository root, run “(cd deploy && unset DOCKER_DEFAULT_PLATFORM && COMPOSE_DISABLE_ENV_FILE=1 docker compose -f compose.yaml -f compose.desktop.yaml pull --policy missing postgres)” to see Docker’s error.' : '';
  return new Error(summary + retry);
}

function exitDetail(code, signal) {
  if (signal) return `Stopped by ${signal}.`;
  return Number.isInteger(code) ? `Exit code ${code}.` : 'Exit status unavailable.';
}

const startupSteps = new Set([
  'checking the packaged desktop images', 'checking the PostgreSQL image', 'preparing PostgreSQL files', 'starting the PostgreSQL container',
  'connecting to PostgreSQL', 'preparing the OpenBao seal', 'starting OpenBao', 'initializing OpenBao',
  'preparing the OpenPencil editor image', 'building the interface', 'building missing Studio images', 'waiting for the local services to become healthy',
  'downloading the prebuilt OpenPencil editor', 'verifying and loading the OpenPencil editor',
  'starting the local runner',
]);

function prepareStack(here, data, signal, onProgress, ...action) {
  return new Promise((resolve, reject) => {
    const child = spawn('bash', [join(here, 'single-node.sh'), data, join(here, '../../../deploy'), ...action], {
      signal, stdio: ['ignore', 'pipe', 'pipe'],
    });
    let step = 'starting local services';
    let diagnostic = '';
    const builds = new Map();
    function read(line, fromShell) {
      const marker = 'Studio startup: ';
      if (fromShell && line.startsWith(marker) && startupSteps.has(line.slice(marker.length))) {
        step = line.slice(marker.length);
        diagnostic = '';
        builds.clear();
        onProgress(step[0].toUpperCase() + step.slice(1) + '…');
        return;
      }
      // Keep enough for the failure classifier without retaining the entire build output.
      diagnostic = (diagnostic + '\n' + line.slice(-8192)).slice(-65536);
      if (step !== 'building missing Studio images') return;
      // Only pass known service names and numeric counters from BuildKit to the window.
      const stage = /^#\d+ \[(web|server|editor) (?:[\w.-]+ )?(\d{1,3})\/(\d{1,3})\]/.exec(line);
      if (!stage) return;
      const [, service, current, total] = stage;
      const label = `${service === 'web' ? 'gateway' : service}: step ${current} of ${total}`;
      if (builds.get(service) === label) return;
      builds.set(service, label);
      onProgress('Building local images — ' + [...builds.values()].join(', '));
    }
    createInterface({ input: child.stdout, crlfDelay: Infinity }).on('line', line => read(line, false));
    createInterface({ input: child.stderr, crlfDelay: Infinity }).on('line', line => read(line, true));
    child.once('error', reject);
    child.once('close', (code, reason) => {
      if (signal.aborted) return reject(signal.reason);
      if (code === 0) return resolve(undefined);
      reject(startupFailure(step, diagnostic, code, reason, join(data, 'runner')));
    });
  });
}

// Each handshake uses the authority copied from this desktop's Compose project.
// Reading the peer from that verified socket also follows normal leaf renewal.
function exchange(ca, path, body, cookie, requestKey) {
  return new Promise((resolve, reject) => {
    const headers = { 'content-type': 'application/json', 'connect-protocol-version': '1', origin: localWebsite };
    if (cookie) headers.cookie = cookie;
    if (requestKey) headers['Lgtm-Request-Key'] = requestKey;
    const req = request(localWebsite + path, { ca, agent: false, headers, method: body ? 'POST' : 'GET', timeout: 10000 }, res => {
      const fingerprint = new X509Certificate(/** @type {import('node:tls').TLSSocket} */ (res.socket).getPeerCertificate().raw).fingerprint256;
      const chunks = [];
      let size = 0;
      res.on('error', reject);
      res.on('data', chunk => {
        size += chunk.length;
        if (size > 65536) res.destroy(new Error('The local server returned an oversized response.'));
        else chunks.push(chunk);
      });
      res.on('end', () => {
        if (res.statusCode >= 300) return reject(new Error('The local server refused the startup request.'));
        try {
          resolve({ fingerprint, cookies: res.headers['set-cookie'], body: body ? JSON.parse(Buffer.concat(chunks).toString()) : null });
        } catch { reject(new Error('The local server returned an unreadable response.')); }
      });
    });
    req.on('error', reject);
    req.on('timeout', () => req.destroy(new Error('The local server timed out.')));
    req.end(body && JSON.stringify(body));
  });
}

export async function startSingleNode(here, data, signal, onExit, runnerEnv = process.env, onProgress = () => {}, ask = exchange) {
  await prepareStack(here, data, signal, onProgress);
  const ca = await readFile(join(data, 'website.crt'));
  const server = await ask(ca, getServer, {});
  checkContract(server.body);
  if (!existsSync(join(data, 'runner/identity.json'))) await prepareStack(here, data, signal, onProgress, 'enroll');
  const approval = join(data, 'approve-local');
  if (existsSync(approval)) {
    const identity = JSON.parse(await readFile(join(data, 'runner/identity.json'), 'utf8'));
    const password = (await readFile(join(data, 'website.password'), 'utf8')).trim();
    const login = await ask(ca, signIn, { password });
    const cookie = login.cookies?.map(value => value.split(';')[0]).join('; ');
    if (!cookie || !identity.machineId) throw new Error('Studio could not authorize its local runner.');
    await ask(ca, approveRunner, {
      id: identity.machineId, name: 'This computer', runsAgents: true, runsTests: true, runsPreviews: true,
    }, cookie, 'desktop-local-' + identity.machineId);
    await unlink(approval);
  }
  const runner = join(data, 'bin/lgtm-runner');
  const env = { ...runnerEnv, LGTM_RUNNER_STATE_DIR: join(data, 'runner') };
  // The runner's own output goes nowhere, because its agents outlive this app and would keep the pipe.
  const refused = await new Promise(resolve => {
    execFile(runner, ['check-folder'], { env, signal, timeout: 10000, killSignal: 'SIGKILL' },
      (_error, _output, log) => resolve(refusedFolder(log, env.LGTM_RUNNER_STATE_DIR)));
  });
  signal.throwIfAborted();
  if (refused) throw new Error(refused);
  const client = spawn(runner, ['run'], { env, stdio: 'ignore', signal });
  let spawnFailed = false;
  client.once('error', () => { spawnFailed = true; });
  client.once('close', (code, reason) => {
    if (signal.aborted) return;
    const message = spawnFailed ? 'The local runner could not start.' : `The local runner stopped. ${exitDetail(code, reason)}`;
    console.error(message);
    onExit(message);
  });
  return async (certificate) => {
    const peer = await ask(ca, '/healthz');
    return new X509Certificate(certificate.data).fingerprint256 === peer.fingerprint;
  };
}
