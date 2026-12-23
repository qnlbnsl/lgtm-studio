import { execFile, execFileSync, spawnSync } from 'node:child_process';
import { createHash, X509Certificate } from 'node:crypto';
import { chmodSync, existsSync, mkdtempSync, readFileSync, readdirSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { createServer as createTlsServer } from 'node:https';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { promisify } from 'node:util';
import { expect, test } from '@playwright/test';
import { runnerInstallCommand, enrollmentCommand, installCommand, shellArgument, validRunnerTls } from '../src/server/runner-installer';

// The line that step 1 of "Add machine" shows runs under a real sh, with stand-ins for curl and
// bash that record what they receive (review round 1 of issue 1661).

const hostile = "https://studio.example.net/a;b$(touch pwned) c'd";

function scratch() {
  const folder = mkdtempSync(join(tmpdir(), 'runner-installer-'));
  const bin = join(folder, 'bin');
  execFileSync('mkdir', [bin]);
  for (const tool of ['sh', 'rm', 'mktemp', 'cat']) {
    const real = execFileSync('/bin/sh', ['-c', `command -v ${tool}`]).toString().trim();
    symlinkSync(real, join(bin, tool));
  }
  const sh = execFileSync('/bin/sh', ['-c', 'command -v sh']).toString().trim();
  // curl writes an installer to its output, or exits with STUB_EXIT and curl's message.
  writeFileSync(join(bin, 'curl'), `#!${sh}
for a in "$@"; do printf '%s\\n' "$a" >>"$LOG/curl"; done
if [ "\${STUB_EXIT:-0}" != 0 ]; then echo "curl: (22) The requested URL returned error: 404" >&2; exit "$STUB_EXIT"; fi
printf '#!/bin/sh\\n'
`);
  // bash records its arguments and each line of the script it reads from its input.
  writeFileSync(join(bin, 'bash'), `#!${sh}
for a in "$@"; do printf '%s\\n' "$a" >>"$LOG/bash"; done
while IFS= read -r line; do printf 'script %s\\n' "$line" >>"$LOG/bash"; done
exit 0
`);
  chmodSync(join(bin, 'curl'), 0o755);
  chmodSync(join(bin, 'bash'), 0o755);
  const run = (command: string, env: Record<string, string> = {}) => spawnSync('/bin/sh', ['-c', command], {
    cwd: folder, env: { PATH: bin, LOG: folder, TMPDIR: folder, ...env }, encoding: 'utf8',
  });
  const lines = (name: string) => existsSync(join(folder, name)) ? readFileSync(join(folder, name), 'utf8').split('\n').slice(0, -1) : [];
  return { folder, run, lines, done: () => rmSync(folder, { recursive: true, force: true }) };
}

test('a value reaches the shell as one argument', () => {
  const box = scratch();
  try {
    for (const value of [hostile, 'http://[::1]:8443', "it's", "'", '\\$`"!*?;&|<>\n']) {
      const result = box.run(`printf %s ${shellArgument(value)}`);
      expect(result.stdout).toBe(value);
    }
    expect(existsSync(join(box.folder, 'pwned'))).toBe(false);
  } finally {
    box.done();
  }
});

test('the enrollment command refuses unsafe addresses and missing or malformed installer versions', () => {
  for (const digest of ['', 'A'.repeat(64), 'a'.repeat(63), 'a'.repeat(64) + "'"]) {
    expect(enrollmentCommand('https://studio.example.test', digest)).toBe('');
  }
  for (const address of [hostile, 'file:///tmp', 'https://a:b@example.test', 'https://example.test/?secret', 'https://example.test/#secret',
    'http://[::]', 'http://example.test:0', 'http://example.test:65536', 'https://example.test/a/../b', 'http://bad\nname.test']) {
    expect(enrollmentCommand(address, 'a'.repeat(64))).toBe('');
  }
});

for (const platform of ['linux-amd64', 'linux-arm64', 'darwin-arm64'] as const) {
  test(`the ${platform} command checks the exact installer before running bash`, () => {
    const box = scratch();
    try {
      const hash = platform === 'darwin-arm64' ? 'shasum' : 'sha256sum';
      symlinkSync(execFileSync('/bin/sh', ['-c', `command -v ${hash}`]).toString().trim(), join(box.folder, 'bin', hash));
      const body = '#!/bin/bash\nexit 0\n';
      const digest = createHash('sha256').update(body).digest('hex');
      const address = 'http://[2001:db8::1]:8080/proxy';
      const command = enrollmentCommand(address + '/', digest, platform);
      writeFileSync(join(box.folder, 'bin/curl'), `#!/bin/sh
printf '%s\\n' "$@" >>"$LOG/curl"
while [ "$#" -gt 0 ]; do
  if [ "$1" = -o ]; then printf %s "$BODY" >"$2"; break; fi
  shift
done
exit "\${STUB_EXIT:-0}"
`);
      expect(box.run(command, { BODY: body + 'unexpected bytes' }).status).not.toBe(0);
      expect(box.run(command, { BODY: body, STUB_EXIT: '22' }).status).not.toBe(0);
      expect(box.lines('bash')).toEqual([]);
      const result = box.run(command, { BODY: body });
      expect(result.status, result.stderr).toBe(0);
      expect(box.lines('curl')).toContain(`${address}/install/${digest}/lgtm-runner.sh`);
      expect(box.lines('bash').slice(1)).toEqual(['--server', address, '--enroll', '--platform', platform]);
      expect(readdirSync(box.folder).filter(name => name.startsWith('lgtm.'))).toEqual([]);
    } finally {
      box.done();
    }
  });
}

function selfSigned(folder: string) {
  const key = join(folder, 'key.pem');
  const cert = join(folder, 'server.pem');
  execFileSync('openssl', ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes', '-days', '1',
    '-subj', '/CN=studio.example.test', '-addext', 'subjectAltName=IP:127.0.0.1', '-addext', 'basicConstraints=critical,CA:FALSE',
    '-keyout', key, '-out', cert], { stdio: 'ignore' });
  const certificatePem = readFileSync(cert, 'utf8');
  const spki = new X509Certificate(certificatePem).publicKey.export({ type: 'spki', format: 'der' });
  const publicKeyPin = createHash('sha256').update(spki).digest('base64');
  return { key: readFileSync(key), tls: { certificatePem, publicKeyPin } };
}

test('local enrollment requires one public certificate, a canonical SHA-256 pin and HTTPS', () => {
  const box = scratch();
  try {
    const { tls } = selfSigned(box.folder);
    expect(validRunnerTls(tls)).toBe(true);
    expect(enrollmentCommand('http://studio.example.test', 'a'.repeat(64), undefined, tls)).toBe('');
    for (const invalid of [
      ...['', '-----BEGIN CERTIFICATE-----\nMIIAAA==\n-----END CERTIFICATE-----', tls.certificatePem.repeat(2),
        tls.certificatePem.replace('CERTIFICATE', 'PRIVATE KEY'),
        tls.certificatePem.replace(/\n.{4}/, '\n'), tls.certificatePem + '$(touch pwned)'].map(certificatePem => ({ ...tls, certificatePem })),
      ...['', 'a'.repeat(43), 'a'.repeat(43) + '=', tls.publicKeyPin + ';bad'].map(publicKeyPin => ({ ...tls, publicKeyPin })),
    ]) {
      expect(validRunnerTls(invalid)).toBe(false);
      expect(enrollmentCommand('https://studio.example.test', 'a'.repeat(64), undefined, invalid)).toBe('');
    }
  } finally {
    box.done();
  }
});

test('the bootstrap verifies the HTTPS certificate, public key and digest before passing trust to the installer', async () => {
  const box = scratch();
  try {
    const { key, tls } = selfSigned(box.folder);
    const other = selfSigned(box.folder).tls;
    const script = '#!/bin/bash\nexit 0\n';
    const digest = createHash('sha256').update(script).digest('hex');
    const requests: string[] = [];
    const server = createTlsServer({ key, cert: tls.certificatePem }, (req, res) => {
      requests.push(req.url!);
      if (req.url!.startsWith('/redirect/')) res.writeHead(302, { Location: '/elsewhere' }).end();
      else res.end(script);
    });
    await new Promise<void>(done => server.listen(0, '127.0.0.1', done));
    try {
      const address = `https://127.0.0.1:${(server.address() as AddressInfo).port}`;
      const bin = join(box.folder, 'bin');
      rmSync(join(bin, 'curl'));
      for (const tool of ['curl', 'sha256sum']) {
        symlinkSync(execFileSync('/bin/sh', ['-c', `command -v ${tool}`]).toString().trim(), join(bin, tool));
      }
      const run = (trust: typeof tls, path = '', sum = digest) => {
        const command = enrollmentCommand(address + path, sum, 'linux-amd64', trust);
        expect(command).not.toContain('\n');
        expect(command).toContain('--pinnedpubkey');
        return promisify(execFile)('/bin/sh', ['-c', command + ' </dev/null'], {
          cwd: box.folder, env: { PATH: bin, TMPDIR: box.folder, LOG: box.folder },
        });
      };
      await expect(run({ ...tls, certificatePem: other.certificatePem })).rejects.toThrow();
      await expect(run({ ...tls, publicKeyPin: other.publicKeyPin })).rejects.toThrow();
      expect(requests).toEqual([]);
      await expect(run(tls, '/redirect')).rejects.toThrow();
      expect(requests).toEqual([`/redirect/install/${digest}/lgtm-runner.sh`]);
      await expect(run(tls, '', '0'.repeat(64))).rejects.toThrow();
      expect(box.lines('bash')).toEqual([]);
      await run(tls);
      expect(box.lines('bash').slice(1)).toEqual(['--server', address, '--enroll', '--platform', 'linux-amd64',
        '--cacert', expect.stringContaining('lgtm.'), '--pinnedpubkey', 'sha256//' + tls.publicKeyPin]);
      expect(readdirSync(box.folder).filter(name => name.startsWith('lgtm.'))).toEqual([]);
    } finally {
      await new Promise<void>(done => server.close(() => done()));
    }
  } finally {
    box.done();
  }
});

test('the line pipes the installer into bash and passes the address as data', () => {
  const box = scratch();
  try {
    const result = box.run(installCommand(hostile));
    expect(result.status, result.stderr).toBe(0);
    expect(existsSync(join(box.folder, 'pwned'))).toBe(false);
    expect(installCommand('http://studio.example.net:8080'))
      .toBe("curl -fsSL --globoff 'http://studio.example.net:8080/install/lgtm-runner.sh' | bash -s -- --server 'http://studio.example.net:8080'");
    expect(box.lines('curl')).toEqual(['-fsSL', '--globoff', hostile + '/install/lgtm-runner.sh']);
    // Bash reads the installer from the pipe and gets the address as its one argument.
    expect(box.lines('bash')).toEqual(['-s', '--', '--server', hostile, 'script #!/bin/sh']);
  } finally {
    box.done();
  }
});

test('a bracketed prefix reaches the real curl as it is, not as a pattern', () => {
  // A proxy may serve the site under a prefix such as /lab[blue], which curl reads as a pattern
  // without --globoff (review round 1, finding 4). The real curl fetches a file address here.
  const box = scratch();
  try {
    const curl = spawnSync('/bin/sh', ['-c', 'command -v curl'], { encoding: 'utf8' }).stdout.trim();
    const prefix = join(box.folder, 'lab[blue]');
    execFileSync('mkdir', ['-p', join(prefix, 'install')]);
    writeFileSync(join(prefix, 'install/lgtm-runner.sh'), '#!/bin/sh\n');
    rmSync(join(box.folder, 'bin/curl'));
    symlinkSync(curl, join(box.folder, 'bin/curl'));
    const result = box.run(installCommand('file://' + prefix));
    expect(result.stderr).not.toContain('curl:');
    expect(box.lines('bash')).toEqual(['-s', '--', '--server', 'file://' + prefix, 'script #!/bin/sh']);
  } finally {
    box.done();
  }
});

test('a failed fetch shows curl\'s message and gives bash no script to run', () => {
  // The line's exit status is the one that a pipe gives, which is bash's: bash reads an empty
  // script and exits with 0 (review round 1 of the four decisions, finding 8).
  const box = scratch();
  try {
    const failed = box.run(installCommand('http://studio.example.net'), { STUB_EXIT: '22' });
    expect(failed.stderr, 'curl\'s message is shown').toContain('curl: (22)');
    expect(box.lines('bash').filter((line) => line.startsWith('script ')), 'bash ran no script text').toEqual([]);
  } finally {
    box.done();
  }
});

test('every address and scheme gets the line when the server serves the installer', async () => {
  const filled = "#!/usr/bin/env bash\nserved_sha256='lgtm-runner-linux-amd64=" + 'a'.repeat(64) + "'\n";
  const fetched: string[] = [];
  const real = globalThis.fetch;
  globalThis.fetch = (async (input: RequestInfo | URL) => { fetched.push(String(input)); return new Response(filled); }) as typeof fetch;
  try {
    for (const url of ['http://studio.example.net', 'http://192.0.2.10:8080', 'https://studio.example.net/lgtm', 'http://127.0.0.1:4180']) {
      expect(await runnerInstallCommand(url), url).toBe(installCommand(url));
    }
    expect(fetched).toContain('http://studio.example.net/install/lgtm-runner.sh');
    expect(await runnerInstallCommand('sample')).toBeNull();
  } finally {
    globalThis.fetch = real;
  }
});

test('a redirect on the same origin to a filled-in installer gets the served line, and one to another origin does not', async () => {
  // A proxy may redirect the installer to a canonical path of the same origin, which curl -L of the
  // shown line follows (review round 2 of the four decisions, finding 3).
  const filled = "#!/usr/bin/env bash\nserved_sha256='lgtm-runner-linux-amd64=" + 'a'.repeat(64) + "'\n";
  const other = createServer((_request, response) => response.writeHead(200, { 'Content-Type': 'text/plain' }).end(filled));
  await new Promise<void>((done) => other.listen(0, '127.0.0.1', done));
  const elsewhere = `http://127.0.0.1:${(other.address() as AddressInfo).port}`;
  const server = createServer((request, response) => {
    if (request.url === '/install/lgtm-runner.sh') response.writeHead(302, { Location: '/canonical/lgtm-runner.sh' }).end();
    else if (request.url === '/away/install/lgtm-runner.sh') response.writeHead(302, { Location: elsewhere + '/lgtm-runner.sh' }).end();
    else if (request.url === '/empty/install/lgtm-runner.sh') response.writeHead(302, { Location: '/blank.sh' }).end();
    else if (request.url === '/blank.sh') response.writeHead(200, { 'Content-Type': 'text/plain' }).end('#!/usr/bin/env bash\nserved_sha256=\'\'\n');
    else response.writeHead(200, { 'Content-Type': 'text/plain' }).end(filled);
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));
  const origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  try {
    expect(await runnerInstallCommand(origin)).toBe(installCommand(origin));
    expect(await runnerInstallCommand(origin + '/away')).toBeNull();
    // The final script is checked as a direct answer is, so an installer without checksums gets none.
    expect(await runnerInstallCommand(origin + '/empty')).toBeNull();
  } finally {
    await new Promise<void>((done) => server.close(() => done()));
    await new Promise<void>((done) => other.close(() => done()));
  }
});

test('the command uses the hidden terminal prompt and never accepts an invitation argument', () => {
  const command = enrollmentCommand('https://studio.example.test', 'b'.repeat(64), 'linux-amd64');
  expect(command).toContain('--enroll --platform linux-amd64');
  expect(command).not.toContain('lgtm1_');
  expect(command).not.toContain(' join ');
  expect(command).not.toContain('| bash');
});
