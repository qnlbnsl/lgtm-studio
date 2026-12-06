import { execFileSync, spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';
import { clientInstallCommand, installCommand, installerAddressAllowed, joinCommand, shellArgument } from '../src/server/client-installer';

// The line that step 1 of "Add machine" shows runs under a real sh, with stand-ins for curl and
// bash that record what they receive (review round 1 of issue 1661).

const hostile = "https://studio.example.net/a;b$(touch pwned) c'd";

function scratch() {
  const folder = mkdtempSync(join(tmpdir(), 'client-installer-'));
  const bin = join(folder, 'bin');
  execFileSync('mkdir', [bin]);
  for (const tool of ['sh', 'rm', 'mktemp', 'cat']) {
    const real = execFileSync('/bin/sh', ['-c', `command -v ${tool}`]).toString().trim();
    symlinkSync(real, join(bin, tool));
  }
  const sh = execFileSync('/bin/sh', ['-c', 'command -v sh']).toString().trim();
  // curl writes a body, prints the status code that STUB_CODE names, and exits with STUB_EXIT.
  writeFileSync(join(bin, 'curl'), `#!${sh}
for a in "$@"; do printf '%s\\n' "$a" >>"$LOG/curl"; done
while [ $# -gt 0 ]; do [ "$1" = -o ] && out=$2; shift; done
if [ "\${STUB_EXIT:-0}" != 0 ]; then echo "curl: (22) The requested URL returned error: 404" >&2; exit "$STUB_EXIT"; fi
printf '#!/bin/sh\\n' >"$out"
printf '%s' "\${STUB_CODE:-200}"
`);
  writeFileSync(join(bin, 'bash'), `#!${sh}
for a in "$@"; do printf '%s\\n' "$a" >>"$LOG/bash"; done
[ -f "$1" ] && printf 'present\\n' >>"$LOG/bash"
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

test('the line passes the address as data and runs the installer only after an answer of 200', () => {
  const box = scratch();
  try {
    const result = box.run(installCommand(hostile));
    expect(result.status, result.stderr).toBe(0);
    expect(existsSync(join(box.folder, 'pwned'))).toBe(false);
    const curl = box.lines('curl');
    expect(curl[0]).toBe('-q');
    expect(curl).toEqual(expect.arrayContaining(['-fsSg', '--proto', '=https', '--max-time', '60']));
    expect(curl).not.toContain('-L');
    expect(curl.at(-1)).toBe(hostile + '/install/lgtm-client.sh');
    const bash = box.lines('bash');
    expect(bash.slice(1)).toEqual(['--server', hostile, 'present']);
    expect(existsSync(bash[0]!), 'the temporary file stays').toBe(false);
  } finally {
    box.done();
  }
});

test('a failed fetch fails the line with curl\'s message and runs nothing', () => {
  const box = scratch();
  try {
    const failed = box.run(installCommand('https://studio.example.net'), { STUB_EXIT: '22' });
    expect(failed.status).toBe(22);
    expect(failed.stderr).toContain('curl: (22)');
    expect(box.lines('bash')).toEqual([]);
    const moved = box.run(installCommand('https://studio.example.net'), { STUB_CODE: '302' });
    expect(moved.status).not.toBe(0);
    expect(moved.stderr).toContain('answered HTTP 302');
    expect(box.lines('bash')).toEqual([]);
  } finally {
    box.done();
  }
});

test('a loopback address goes past the proxies, and a bracketed address is not a pattern', () => {
  const box = scratch();
  try {
    const result = box.run(installCommand('http://[::1]:8443'));
    expect(result.status, result.stderr).toBe(0);
    const curl = box.lines('curl');
    expect(curl).toEqual(expect.arrayContaining(['-fsSg', '--proto', '=http', '--noproxy', '*']));
    expect(curl.at(-1)).toBe('http://[::1]:8443/install/lgtm-client.sh');
    expect(box.lines('bash').slice(1, 3)).toEqual(['--server', 'http://[::1]:8443']);
  } finally {
    box.done();
  }
});

test('an https address or an http address of any host gets the line', async () => {
  for (const url of ['https://studio.example.net', 'https://studio.example.net/lgtm', 'http://127.0.0.1:4180', 'http://localhost:4180', 'http://[::1]:4180',
    'http://studio.example.net', 'http://studio.example.net:8080', 'http://192.0.2.10:8787']) {
    expect(installerAddressAllowed(url), url).toBe(true);
  }
  for (const url of ['sample', 'ftp://studio.example.net', 'http://127.0.0.1:4180/a%20b', 'https://user@studio.example.net', 'http://studio.example.net/?x']) {
    expect(installerAddressAllowed(url), url).toBe(false);
  }
  // An http address of the network gets the line without the loopback route past the proxy variables.
  const line = installCommand('http://studio.example.net:8787');
  expect(line).toContain('--proto =http ');
  expect(line).not.toContain('--noproxy');
  expect(line).not.toContain('--resolve');
  const fetched: string[] = [];
  const real = globalThis.fetch;
  globalThis.fetch = (async (input: RequestInfo | URL) => { fetched.push(String(input)); throw new Error('no network'); }) as typeof fetch;
  try {
    expect(await clientInstallCommand('ftp://studio.example.net')).toBeNull();
    expect(fetched).toEqual([]);
  } finally {
    globalThis.fetch = real;
  }
});

test('step 1 offers exactly the addresses that the installer\'s own check accepts', () => {
  // The condition of --server, read from the installer itself, refuses an address when it holds.
  const installer = readFileSync(fileURLToPath(new URL('../../../deploy/install-client.sh', import.meta.url)), 'utf8');
  const refuses = /\n {4}(if \[\[ -n \$server \]\] &&[\s\S]*?); then\n {8}fail "--server/.exec(installer)?.[1];
  expect(refuses).toBeTruthy();
  const check = `server=$1; ${refuses}; then exit 1; fi; exit 0`;
  for (const url of ['https://studio.example.net', 'https://studio.example.net/lgtm', 'http://127.0.0.1:4180', 'http://localhost:4180',
    'http://[::1]:4180', 'http://studio.example.net:8080', 'http://192.0.2.10:8787', 'http://[2001:db8::1]:8787/lgtm',
    'ftp://studio.example.net', 'http://127.0.0.1:4180/a%20b', 'https://user@studio.example.net', 'http://studio.example.net/?x', 'http://studio example']) {
    const accepted = spawnSync('bash', ['-c', check, '-', url]).status === 0;
    expect(installerAddressAllowed(url), url).toBe(accepted);
  }
});

test('the probe refuses a redirect, even to a filled-in installer', async () => {
  const filled = "#!/usr/bin/env bash\nserved_sha256='lgtm-client-linux-amd64=" + 'a'.repeat(64) + "'\n";
  const server = createServer((request, response) => {
    if (request.url === '/install/lgtm-client.sh') response.writeHead(302, { Location: '/elsewhere/lgtm-client.sh' }).end();
    else response.writeHead(200, { 'Content-Type': 'text/plain' }).end(filled);
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));
  const origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  try {
    expect(await clientInstallCommand(origin)).toBeNull();
    // The same server without the redirect gets the line, so the refusal is the redirect's.
    expect(await clientInstallCommand(origin + '/elsewhere')).toBe(installCommand(origin + '/elsewhere'));
  } finally {
    await new Promise<void>((done) => server.close(() => done()));
  }
});

test('every loopback address goes past the proxies, and localhost connects to 127.0.0.1', () => {
  const box = scratch();
  try {
    const cases: [string, string[], string[]][] = [
      ['http://localhost:4180', ['--proto', '=http', '--noproxy', '*', '--resolve', 'localhost:4180:127.0.0.1'], []],
      ['https://localhost', ['--proto', '=https', '--noproxy', '*', '--resolve', 'localhost:443:127.0.0.1'], []],
      ['http://localhost', ['--resolve', 'localhost:80:127.0.0.1'], []],
      ['https://127.0.0.1:8443', ['--proto', '=https', '--noproxy', '*'], ['--resolve']],
      ['https://studio.example.net', ['--proto', '=https'], ['--noproxy', '--resolve']],
    ];
    for (const [url, present, absent] of cases) {
      rmSync(join(box.folder, 'curl'), { force: true });
      const result = box.run(installCommand(url));
      expect(result.status, `${url}: ${result.stderr}`).toBe(0);
      const curl = box.lines('curl');
      for (let i = 0; i < present.length; i += 2) {
        const at = curl.indexOf(present[i]!);
        expect(at, `${url}: ${present[i]}`).toBeGreaterThanOrEqual(0);
        expect(curl[at + 1], `${url}: the value of ${present[i]}`).toBe(present[i + 1]);
      }
      for (const flag of absent) expect(curl, `${url}: ${flag}`).not.toContain(flag);
      expect(curl.at(-1)).toBe(url + '/install/lgtm-client.sh');
    }
  } finally {
    box.done();
  }
});

test('step 2 gives the address and the token as one argument each, and keeps the tilde of the program', () => {
  const box = scratch();
  try {
    const sh = execFileSync('/bin/sh', ['-c', 'command -v sh']).toString().trim();
    execFileSync('mkdir', ['-p', join(box.folder, 'home/.local/bin')]);
    const program = join(box.folder, 'home/.local/bin/lgtm-client');
    writeFileSync(program, `#!${sh}\nfor a in "$@"; do printf '%s\\n' "$a"; done\n`);
    chmodSync(program, 0o755);
    const line = joinCommand('~/.local/bin/lgtm-client', 'http://[::1]:8787', "lgtm1_a'b*c");
    const zsh = spawnSync('/bin/sh', ['-c', 'command -v zsh'], { encoding: 'utf8' }).stdout.trim();
    for (const shell of [sh, ...(zsh ? [zsh] : [])]) {
      const result = spawnSync(shell, ['-c', line], { cwd: box.folder, env: { HOME: join(box.folder, 'home'), PATH: '/usr/bin:/bin' }, encoding: 'utf8' });
      expect(result.status, `${shell}: ${result.stderr}`).toBe(0);
      expect(result.stdout, shell).toBe("join\nhttp://[::1]:8787\nlgtm1_a'b*c\n");
    }
    expect(joinCommand('lgtm-client', 'https://studio.example.net', 'lgtm1_x')).toBe("lgtm-client join 'https://studio.example.net' 'lgtm1_x'");
  } finally {
    box.done();
  }
});
