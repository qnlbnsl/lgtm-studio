// Temporary development launcher. It builds the Go helper before Electron starts.
import { spawn } from 'node:child_process';
import { chmod, mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const desktop = fileURLToPath(new URL('../desktop/', import.meta.url));
const root = fileURLToPath(new URL('../../', import.meta.url));
const args = process.argv.slice(2);
let privateDir;
try {
  if (args.includes('--debug-credential-stdin')) {
    // The heredoc is provisioning input. Never copy it into an argument or log.
    let credential = '';
    for await (const piece of process.stdin) {
      credential += piece;
      if (credential.length > 16384) throw new Error('debug credential input exceeds its bound');
    }
    credential = credential.trim();
    if (!credential) throw new Error('debug credential input is empty');
    privateDir = await mkdtemp(join(tmpdir(), 'lgtm-debug-'));
    await chmod(privateDir, 0o700);
    const file = join(privateDir, 'credential');
    await writeFile(file, credential + '\n', { mode: 0o600, flag: 'wx' });
    args.splice(args.indexOf('--debug-credential-stdin'), 1, '--debug-credential-file=' + file);
  }
  await mkdir(join(desktop, '.debug-bin'), { recursive: true });
  const helper = join(desktop, '.debug-bin', 'lgtm-log-forwarder');
  const run = (exe, argv, options) => new Promise((resolve, reject) => {
    const child = spawn(exe, argv, options);
    child.once('error', reject);
    child.once('exit', (code, signal) => code === 0 ? resolve() : reject(new Error(`${exe} exited (${code ?? signal})`)));
  });
  await run('go', ['build', '-o', helper, './src/debuglog/cmd/lgtm-log-forwarder'], { cwd: root, stdio: 'inherit' });
  const { default: electron } = await import('../desktop/node_modules/electron/index.js');
  await run(electron, ['.', '--', ...args], { cwd: desktop, stdio: 'inherit', env: { ...process.env, LGTM_DEBUG_FORWARDER: helper } });
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
} finally {
  if (privateDir) await rm(privateDir, { recursive: true, force: true });
}
