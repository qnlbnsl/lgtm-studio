import { execFile, spawn } from 'node:child_process';
import { readFile, unlink } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { join } from 'node:path';
import { request } from 'node:https';
import { promisify } from 'node:util';
import { X509Certificate } from 'node:crypto';

export const localWebsite = 'https://127.0.0.1:18878';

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
    const output = String(error.stderr || '') + String(error.stdout || '');
    const phase = [...output.matchAll(/^Starting (PostgreSQL|OpenBao|the website and server|the local client)$/gm)].at(-1)?.[1] || 'local services';
    let hint = 'Check the Docker Compose installation and the available disk space.';
    if (/port is already allocated|address already in use/i.test(output)) hint = 'A desktop port is already in use.';
    if (/failed to (fetch|resolve|download)|network is unreachable|lookup .* timed out|proxyconnect|too many requests/i.test(output)) hint = 'Docker could not download a required image or build dependency.';
    if (/permission denied.*docker|cannot connect to the docker daemon/i.test(output)) hint = 'Studio needs access to the running Docker engine.';
    throw new Error(`Could not start ${phase}. ${hint}`);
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
