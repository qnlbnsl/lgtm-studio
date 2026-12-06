import { execFileSync, spawnSync } from 'node:child_process';
import { chmodSync, existsSync, mkdtempSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';
import { clientInstallCommand, installCommand, joinCommand, shellArgument } from '../src/server/client-installer';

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

test('the line pipes the installer into bash and passes the address as data', () => {
  const box = scratch();
  try {
    const result = box.run(installCommand(hostile));
    expect(result.status, result.stderr).toBe(0);
    expect(existsSync(join(box.folder, 'pwned'))).toBe(false);
    expect(installCommand('http://studio.example.net:8080'))
      .toBe("curl -fsSL --globoff 'http://studio.example.net:8080/install/lgtm-client.sh' | bash -s -- --server 'http://studio.example.net:8080'");
    expect(box.lines('curl')).toEqual(['-fsSL', '--globoff', hostile + '/install/lgtm-client.sh']);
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
    writeFileSync(join(prefix, 'install/lgtm-client.sh'), '#!/bin/sh\n');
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
  const filled = "#!/usr/bin/env bash\nserved_sha256='lgtm-client-linux-amd64=" + 'a'.repeat(64) + "'\n";
  const fetched: string[] = [];
  const real = globalThis.fetch;
  globalThis.fetch = (async (input: RequestInfo | URL) => { fetched.push(String(input)); return new Response(filled); }) as typeof fetch;
  try {
    for (const url of ['http://studio.example.net', 'http://192.0.2.10:8080', 'https://studio.example.net/lgtm', 'http://127.0.0.1:4180']) {
      expect(await clientInstallCommand(url), url).toBe(installCommand(url));
    }
    expect(fetched).toContain('http://studio.example.net/install/lgtm-client.sh');
    expect(await clientInstallCommand('sample')).toBeNull();
  } finally {
    globalThis.fetch = real;
  }
});

test('a redirect on the same origin to a filled-in installer gets the served line, and one to another origin does not', async () => {
  // A proxy may redirect the installer to a canonical path of the same origin, which curl -L of the
  // shown line follows (review round 2 of the four decisions, finding 3).
  const filled = "#!/usr/bin/env bash\nserved_sha256='lgtm-client-linux-amd64=" + 'a'.repeat(64) + "'\n";
  const other = createServer((_request, response) => response.writeHead(200, { 'Content-Type': 'text/plain' }).end(filled));
  await new Promise<void>((done) => other.listen(0, '127.0.0.1', done));
  const elsewhere = `http://127.0.0.1:${(other.address() as AddressInfo).port}`;
  const server = createServer((request, response) => {
    if (request.url === '/install/lgtm-client.sh') response.writeHead(302, { Location: '/canonical/lgtm-client.sh' }).end();
    else if (request.url === '/away/install/lgtm-client.sh') response.writeHead(302, { Location: elsewhere + '/lgtm-client.sh' }).end();
    else if (request.url === '/empty/install/lgtm-client.sh') response.writeHead(302, { Location: '/blank.sh' }).end();
    else if (request.url === '/blank.sh') response.writeHead(200, { 'Content-Type': 'text/plain' }).end('#!/usr/bin/env bash\nserved_sha256=\'\'\n');
    else response.writeHead(200, { 'Content-Type': 'text/plain' }).end(filled);
  });
  await new Promise<void>((done) => server.listen(0, '127.0.0.1', done));
  const origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
  try {
    expect(await clientInstallCommand(origin)).toBe(installCommand(origin));
    expect(await clientInstallCommand(origin + '/away')).toBeNull();
    // The final script is checked as a direct answer is, so an installer without checksums gets none.
    expect(await clientInstallCommand(origin + '/empty')).toBeNull();
  } finally {
    await new Promise<void>((done) => server.close(() => done()));
    await new Promise<void>((done) => other.close(() => done()));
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
