import { execFile, spawn } from 'node:child_process';
import { readFile, unlink } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { join } from 'node:path';
import { request } from 'node:https';
import { promisify } from 'node:util';
import { X509Certificate } from 'node:crypto';

export const localWebsite = 'https://127.0.0.1:18878';

// Docker output can include credentials and signed download URLs. Only show recognized causes.
function startupFailure(error) {
  const stderr = String(error.stderr || '');
  const phase = [...stderr.matchAll(/^Studio startup: ([a-zA-Z ]{1,60})$/gm)].at(-1);
  const output = (phase ? stderr.slice(phase.index) : stderr) + '\n' + String(error.stdout || '');
  const causes = [
    [/This desktop has no packaged client/, 'This computer has no packaged Studio client.'],
    [/docker: command not found|docker: not found/i, 'The launcher could not find the Docker command.'],
    [/cannot connect to the docker daemon|permission denied.*docker\.sock/i, 'Studio could not connect to the Docker engine.'],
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
  ];
  const cause = causes.find(([pattern]) => pattern.test(output))?.[1] || 'The startup command failed.';
  const step = phase?.[1] || 'starting local services';
  const retry = step === 'checking the PostgreSQL image'
    ? '\nFrom the repository root, run “docker compose -f deploy/compose.yaml pull postgres” to see Docker’s error for the exact image.' : '';
  return new Error(`Studio stopped while ${step}. ${cause}${retry}`);
}

// Each handshake uses the authority copied from this desktop's Compose project.
// Reading the peer from that verified socket also follows normal leaf renewal.
function exchange(ca, path, body, cookie, requestKey) {
  return new Promise((resolve, reject) => {
    const headers = { 'content-type': 'application/json', 'connect-protocol-version': '1', origin: localWebsite };
    if (cookie) headers.cookie = cookie;
    if (requestKey) headers['Lgtm-Request-Key'] = requestKey;
    const req = request(localWebsite + path, { ca, agent: false, headers, method: body ? 'POST' : 'GET', timeout: 10000 }, res => {
      const fingerprint = new X509Certificate(res.socket.getPeerCertificate().raw).fingerprint256;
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

export async function startSingleNode(here, data, signal, onExit, clientEnv = process.env) {
  try {
    await promisify(execFile)('bash', [join(here, 'single-node.sh'), data, join(here, '../../deploy')], { signal, maxBuffer: 32 << 20 });
  } catch (error) {
    throw startupFailure(error);
  }
  const ca = await readFile(join(data, 'website.crt'));
  const approval = join(data, 'approve-local');
  if (existsSync(approval)) {
    const identity = JSON.parse(await readFile(join(data, 'client/identity.json'), 'utf8'));
    const password = (await readFile(join(data, 'website.password'), 'utf8')).trim();
    const login = await exchange(ca, '/lgtm.v1.SessionService/SignIn', { password });
    const cookie = login.cookies?.map(value => value.split(';')[0]).join('; ');
    if (!cookie || !identity.machineId) throw new Error('Studio could not authorize its local client.');
    await exchange(ca, '/lgtm.v1.ClientService/ApproveClient', {
      id: identity.machineId, name: 'This computer', runsAgents: true, runsTests: true,
    }, cookie, 'desktop-local-' + identity.machineId);
    await unlink(approval);
  }
  const client = spawn(join(data, 'bin/lgtm-client'), ['run'], {
    env: { ...clientEnv, LGTM_CLIENT_STATE_DIR: join(data, 'client') }, stdio: 'ignore', signal,
  });
  client.on('error', () => { if (!signal.aborted) onExit(); });
  client.on('exit', () => { if (!signal.aborted) onExit(); });
  return async (certificate) => {
    const peer = await exchange(ca, '/healthz');
    return new X509Certificate(certificate.data).fingerprint256 === peer.fingerprint;
  };
}
