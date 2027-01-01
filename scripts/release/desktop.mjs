// Run on the target operating system after installing the pinned Electron distribution.
// Only the verified installer leaves the temporary build directory.
import { spawnSync } from 'node:child_process';
import {
  chmodSync, constants, copyFileSync, cpSync, existsSync, lstatSync, mkdirSync,
  mkdtempSync, readFileSync, readdirSync, renameSync, rmSync, symlinkSync, writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, isAbsolute, join, resolve } from 'node:path';
import { buildMac } from '../../src/client/packaging/mac.mjs';
import { measure } from './release.mjs';

const root = resolve(import.meta.dirname, '../..');
const desktop = join(root, 'src/client/electron');
const packaging = join(root, 'src/client/packaging');
const electron = join(desktop, 'node_modules/electron/dist');
const metadata = JSON.parse(readFileSync(join(desktop, 'package.json')));
const targets = {
  'darwin-arm64': 'macos-arm64.dmg',
  'win32-x64': 'windows-amd64.exe',
  'linux-x64': 'linux-amd64.deb',
};
const signing = {
  darwin: ['MAC_CERTIFICATE_BASE64', 'MAC_CERTIFICATE_PASSWORD', 'APPLE_ID', 'APPLE_APP_SPECIFIC_PASSWORD', 'APPLE_TEAM_ID'],
  win32: ['WINDOWS_CERTIFICATE_BASE64', 'WINDOWS_CERTIFICATE_PASSWORD', 'WINDOWS_TIMESTAMP_URL'],
};

export function options(args, platform = process.platform, arch = process.arch, env = process.env) {
  const [tag, input, output, mode] = args;
  if (!/^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(tag) ||
      ![3, 4].includes(args.length) || (args.length === 4 && mode !== '--publish') ||
      !isAbsolute(input) || !isAbsolute(output)) {
    throw Error('Usage: desktop.mjs vX.Y.Z ABSOLUTE_RESOURCES_DIR ABSOLUTE_EMPTY_OUTPUT_DIR [--publish]');
  }
  const target = targets[`${platform}-${arch}`];
  if (!target) throw Error('Unsupported desktop build host or architecture');
  const credentials = {};
  if (mode) {
    for (const key of signing[platform] ?? []) {
      if (!env[key]?.trim()) throw Error(`Publication requires ${key}`);
      credentials[key] = env[key];
    }
  }
  if (!lstatSync(input).isDirectory() || !lstatSync(output).isDirectory() || readdirSync(output).length) {
    throw Error('Expected a resources directory and a separate empty output directory');
  }
  return { version: tag.slice(1), input, output, artifact: `LGTM-Studio-${target}`, publish: !!mode, credentials };
}

// Never echo command arguments. The macOS tools accept credentials on the command line.
// Do not pass signing credentials to a packaged executable or its subprocesses.
function run(command, args, { status = 0, env = {}, timeout = 600_000 } = {}) {
  const result = spawnSync(command, args, {
    encoding: 'utf8', timeout, windowsHide: true, env: { ...process.env, ...env },
  });
  if (result.error || result.status !== status) {
    throw Error(`${command} failed (${result.error?.code || result.signal || result.status}). ${result.stderr || result.stdout || ''}`);
  }
  return result;
}

function required(path) {
  const entry = lstatSync(path);
  if (!entry.isFile() || !entry.size) throw Error(`Missing regular, nonempty file at ${path}`);
}

const suffix = process.platform === 'win32' ? '.exe' : '';
const binaries = ['lgtm-runner', 'lgtm-server', ...(suffix ? [] : ['lgtm-act'])].map(name => name + suffix);
const modules = readdirSync(desktop).filter(file => ['browser-preload.cjs', 'connected-browser.cjs', 'service-logs.cjs', 'service-logs.html'].includes(file) || (file.endsWith('.mjs') && !file.endsWith('.test.mjs')));

function checkPayload(dir) {
  for (const name of binaries) required(join(dir, 'bin', name));
  for (const file of ['web/index.html', 'editor/index.html', 'editor/THIRD-PARTY-NOTICES.md',
    'editor-provenance/OpenPencil-LICENSE', 'runner-downloads/install-runner.sh',
    'runner-downloads/lgtm-runner.service', 'runner-downloads/dev.lgtmstudio.runner.plist']) {
    required(join(dir, file));
  }
  for (const target of ['linux-amd64', 'linux-arm64', 'darwin-arm64']) {
    for (const program of ['runner', 'act']) required(join(dir, 'runner-downloads', `lgtm-${program}-${target}`));
  }
}

export function stage(input, dest, version) {
  checkPayload(input);
  for (const folder of ['bin', 'web', 'editor', 'editor-provenance', 'runner-downloads']) {
    cpSync(join(input, folder), join(dest, folder), {
      recursive: true, force: false, errorOnExist: true,
      filter(path) {
        const entry = lstatSync(path);
        if (!entry.isDirectory() && !entry.isFile()) throw Error(`Unsupported desktop resource ${path}`);
        return true;
      },
    });
  }
  for (const name of binaries) chmodSync(join(dest, 'bin', name), 0o755);
  const app = join(dest, 'app');
  mkdirSync(app);
  for (const file of modules) {
    required(join(desktop, file));
    copyFileSync(join(desktop, file), join(app, file));
  }
  // The launch window's animation, font and icon load from this folder.
  cpSync(join(desktop, 'launch'), join(app, 'launch'), { recursive: true });
  for (const file of ['LICENSE', 'NOTICE']) copyFileSync(join(root, file), join(app, file));
  writeFileSync(join(app, 'package.json'), JSON.stringify({
    name: 'lgtm-studio', productName: 'LGTM Studio', version,
    type: metadata.type, main: metadata.main, license: metadata.license,
  }));
  rmSync(join(dest, 'default_app.asar'), { force: true });
}

function verify(executable, resources, version) {
  checkPayload(resources);
  for (const name of modules) required(join(resources, 'app', name));
  const app = JSON.parse(readFileSync(join(resources, 'app/package.json')));
  required(join(resources, 'app', app.main));
  if (app.version !== version || existsSync(join(resources, 'default_app.asar'))) throw Error('Incorrect Electron payload');
  // Probe the actual runtime without opening the GUI or touching a user's profile.
  const runtime = run(executable, ['-p', 'process.arch + "/" + process.versions.electron'], {
    env: { ELECTRON_RUN_AS_NODE: '1' }, timeout: 30_000,
  });
  if (runtime.stdout.trim() !== `${process.arch}/${metadata.devDependencies.electron}`) throw Error('Wrong Electron runtime');
  const client = run(join(resources, 'bin/lgtm-runner' + suffix), ['version'], { timeout: 30_000 });
  if (client.stdout.trim() !== version) throw Error('Wrong installed runner version');
  const server = run(join(resources, 'bin/lgtm-server' + suffix), ['--help'], { status: 2, timeout: 30_000 });
  if (!server.stderr.includes('Usage: lgtm-server')) throw Error('Installed server failed its command-line check');
  if (!suffix) run(join(resources, 'bin/lgtm-act'), ['--version'], {
    timeout: 30_000, env: { ACT_DISABLE_VERSION_CHECK: '1' },
  });
}

function linux({ work, artifact, input, version }) {
  // The work directory is private. The installed directories and control
  // files inside it must be readable even on restrictive builders.
  const previous = process.umask(0o022);
  try { buildDebian({ work, artifact, input, version }); }
  finally { process.umask(previous); }
}

function buildDebian({ work, artifact, input, version }) {
  const tree = join(work, 'deb');
  const dir = join(tree, 'opt/lgtm-studio');
  cpSync(electron, dir, { recursive: true });
  renameSync(join(dir, 'electron'), join(dir, 'lgtm-studio'));
  // dpkg installs the Chromium sandbox as root with its required set-user-ID bit.
  chmodSync(join(dir, 'chrome-sandbox'), 0o4755);
  stageClient(input, join(dir, 'resources'), version);
  mkdirSync(join(tree, 'usr/bin'), { recursive: true });
  symlinkSync('/opt/lgtm-studio/lgtm-studio', join(tree, 'usr/bin/lgtm-studio'));
  mkdirSync(join(tree, 'usr/share/applications'), { recursive: true });
  copyFileSync(join(packaging, 'lgtm-studio.desktop'), join(tree, 'usr/share/applications/lgtm-studio.desktop'));
  mkdirSync(join(tree, 'DEBIAN'));
  const control = readFileSync(join(packaging, 'control'), 'utf8').replace('@VERSION@', version);
  writeFileSync(join(tree, 'DEBIAN/control'), control);
  run('dpkg-deb', ['--root-owner-group', '-Zxz', '-z3', '--build', tree, artifact]);
  const unpacked = join(work, 'unpacked');
  run('dpkg-deb', ['--extract', artifact, unpacked]);
  const installed = join(unpacked, 'opt/lgtm-studio');
  verify(join(installed, 'lgtm-studio'), join(installed, 'resources'), version);
}

// The job output binds the installer to the Linux builder even if both downloaded
// files were replaced. Never activate or import a guest during a package check.
export async function verifyWorker(resources, digest) {
  const dir = join(resources, 'worker');
  const checksum = join(dir, 'rootfs.tar.sha256');
  const expected = `${digest}  rootfs.tar\n`;
  if (!/^[0-9a-f]{64}$/.test(digest) || !lstatSync(dir).isDirectory() || readdirSync(dir).length !== 2 ||
      !lstatSync(checksum).isFile() || lstatSync(checksum).size !== expected.length ||
      readFileSync(checksum, 'utf8') !== expected ||
      (await measure(dir, 'rootfs.tar')).sha256 !== digest) {
    throw Error('Windows worker does not match the verified Linux export');
  }
}

export async function stageWorker(input, dest, digest) {
  await verifyWorker(input, digest);
  mkdirSync(join(dest, 'worker'));
  for (const name of ['rootfs.tar', 'rootfs.tar.sha256']) {
    copyFileSync(join(input, 'worker', name), join(dest, 'worker', name), constants.COPYFILE_EXCL);
  }
}

export async function buildWindows({ work, artifact, input, version, publish, credentials, electron,
  stage, run, verify, workerDigest = process.env.WORKER_SHA256,
  nsis = join(process.env['ProgramFiles(x86)'], 'NSIS/makensis.exe') }) {
  const dir = join(work, 'app');
  cpSync(electron, dir, { recursive: true });
  renameSync(join(dir, 'electron.exe'), join(dir, 'LGTM Studio.exe'));
  if (existsSync(join(dir, 'electron_wer.dll'))) renameSync(join(dir, 'electron_wer.dll'), join(dir, 'LGTM Studio_wer.dll'));
  stage(input, join(dir, 'resources'), version);
  await stageWorker(input, join(dir, 'resources'), workerDigest);
  function sign(file) {
    run('pwsh', ['-NoProfile', '-NonInteractive', '-File', join(packaging, 'sign.ps1'), file], { env: credentials });
  }
  if (publish) {
    sign(join(dir, 'LGTM Studio.exe'));
    for (const name of binaries) sign(join(dir, 'resources/bin', name));
  }
  run(nsis, ['/V2', '/NOCONFIG', `/DAPP=${dir}`, `/DOUTPUT=${artifact}`, `/DVERSION=${version}`,
    ...(publish ? ['/DSIGN'] : []), join(packaging, 'installer.nsi')], { env: credentials, timeout: 1_800_000 });
  if (publish) sign(artifact);
  const installed = join(work, 'installation');
  // Exercise an upgrade with an incomplete backup from a previous cleanup.
  const app = join(installed, 'lgtm-studio-app');
  const old = join(installed, 'lgtm-studio-old');
  mkdirSync(app, { recursive: true });
  mkdirSync(old);
  writeFileSync(join(app, 'LGTM Studio.exe'), 'previous version');
  writeFileSync(join(app, 'previous-only'), 'obsolete');
  writeFileSync(join(old, 'leftover'), 'incomplete backup');
  run(artifact, ['/S', '/PROBE']);
  if (existsSync(old) || existsSync(join(app, 'previous-only')) || existsSync(join(installed, 'lgtm-studio-new'))) {
    throw Error('Windows upgrade left stale installation files');
  }
  required(join(installed, 'Uninstall.exe'));
  verify(join(app, 'LGTM Studio.exe'), join(app, 'resources'), version);
  await verifyWorker(join(app, 'resources'), workerDigest);
}

// Install on the release host for its own architecture. Windows runs
// captures in the Linux worker, which carries its own runtime.
function stageClient(input, resources, version) {
  stage(input, resources, version);
  if (process.platform === 'win32') return;
  const dir = join(resources, 'bin/lgtm-ui');
  mkdirSync(dir);
  copyFileSync(process.execPath, join(dir, 'node'));
  copyFileSync(join(dirname(process.execPath), '..', 'LICENSE'), join(dir, 'Node-LICENSE'));
  run(join(dir, 'node'), ['--permission', '--disallow-code-generation-from-strings', '-e',
    'const z=require("node:zlib"); if (!z.createZstdCompress || !z.zstdCompressSync || !z.zstdDecompressSync) process.exit(1)']);
  run('npm', ['install', '--prefix', dir, '--no-audit', '--no-fund', '--ignore-scripts', '--save-exact', '@playwright/test@1.64.1']);
  run(join(dir, 'node'), [join(dir, 'node_modules/playwright/cli.js'), 'install', 'chromium'], {
    env: { PLAYWRIGHT_BROWSERS_PATH: join(dir, 'browsers') },
  });
}

async function main() {
  const config = options(process.argv.slice(2));
  for (const key of Object.values(signing).flat()) delete process.env[key];
  const work = mkdtempSync(join(tmpdir(), 'lgtm-package-'));
  try {
    const artifact = join(work, config.artifact);
    const build = { darwin: buildMac, linux, win32: buildWindows }[process.platform];
    await build({ ...config, work, artifact, electron, stage: stageClient, verify, run });
    required(artifact);
    copyFileSync(artifact, join(config.output, config.artifact), constants.COPYFILE_EXCL);
  } finally {
    rmSync(work, { recursive: true, force: true, maxRetries: 3 });
  }
}

if (import.meta.main) await main();
