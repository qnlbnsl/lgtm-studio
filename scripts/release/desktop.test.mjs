import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import {
  chmodSync, copyFileSync, cpSync, existsSync, lstatSync, mkdirSync, mkdtempSync,
  readFileSync, readdirSync, rmSync, symlinkSync, writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import test from 'node:test';
import { buildWindows, options, stage, stageWorker, verifyWorker } from './desktop.mjs';

function fixture(t) {
  const work = mkdtempSync(join(tmpdir(), 'desktop fixture '));
  t.after(() => rmSync(work, { recursive: true, force: true }));
  const input = join(work, 'resources');
  const output = join(work, 'out');
  mkdirSync(output);
  const write = (name, text = 'fixture') => {
    const file = join(input, name);
    mkdirSync(dirname(file), { recursive: true });
    writeFileSync(file, text);
  };
  for (const file of ['web/index.html', 'editor/index.html', 'editor/THIRD-PARTY-NOTICES.md',
    'editor-provenance/OpenPencil-LICENSE', 'runner-downloads/install-runner.sh',
    'runner-downloads/lgtm-runner.service', 'runner-downloads/dev.lgtmstudio.runner.plist']) write(file);
  for (const target of ['linux-amd64', 'linux-arm64', 'darwin-arm64']) {
    for (const name of ['runner', 'act']) write(`runner-downloads/lgtm-${name}-${target}`);
  }
  const suffix = process.platform === 'win32' ? '.exe' : '';
  write('bin/lgtm-runner' + suffix, '#!/bin/sh\ntest "$1" = version && echo 1.2.3\n');
  write('bin/lgtm-server' + suffix, '#!/bin/sh\ntest "$1" = --help && echo "Usage: lgtm-server" >&2\nexit 2\n');
  if (!suffix) write('bin/lgtm-act', '#!/bin/sh\ntest "$1" = --version\n');
  return { work, input, output, args: ['v1.2.3', input, output] };
}

test('only supported native targets, clean output and explicit publication are accepted', t => {
  const { args, output } = fixture(t);
  assert.equal(options(args, 'linux', 'x64').artifact, 'LGTM-Studio-linux-amd64.deb');
  assert.equal(options(args, 'win32', 'x64').artifact, 'LGTM-Studio-windows-amd64.exe');
  assert.equal(options(args, 'darwin', 'arm64').artifact, 'LGTM-Studio-macos-arm64.dmg');
  assert.throws(() => options(args, 'darwin', 'x64'), /Unsupported/);
  assert.throws(() => options([...args, '--pubilsh']), /Usage/);
  assert.throws(() => options(['v01.2.3', ...args.slice(1)]), /Usage/);
  assert.throws(() => options(['v1.2.3', '.', output]), /Usage/);
  writeFileSync(join(output, '.keep'), '');
  assert.throws(() => options(args), /empty/);
});

test('publication fails when any signing setting is missing and candidates ignore credentials', t => {
  const { args } = fixture(t);
  const pairs = [
    ['darwin', 'arm64', ['MAC_CERTIFICATE_BASE64', 'MAC_CERTIFICATE_PASSWORD', 'APPLE_ID', 'APPLE_TEAM_ID', 'APPLE_APP_SPECIFIC_PASSWORD']],
    ['win32', 'x64', ['WINDOWS_CERTIFICATE_BASE64', 'WINDOWS_CERTIFICATE_PASSWORD', 'WINDOWS_TIMESTAMP_URL']],
  ];
  for (const [platform, arch, keys] of pairs) {
    const env = Object.fromEntries(keys.map(key => [key, 'fixture']));
    assert.deepEqual(options(args, platform, arch, env).credentials, {});
    assert.deepEqual(options([...args, '--publish'], platform, arch, env).credentials, env);
    for (const key of keys) {
      assert.throws(() => options([...args, '--publish'], platform, arch, { ...env, [key]: ' ' }), new RegExp(key));
    }
  }
});

test('staging packages desktop modules and notices without settings, test files or the default app', t => {
  const { input, output } = fixture(t);
  writeFileSync(join(input, 'local.json'), 'do not copy');
  writeFileSync(join(output, 'default_app.asar'), 'placeholder');
  stage(input, output, '1.2.3');
  assert.ok(!existsSync(join(output, 'default_app.asar')));
  assert.ok(!existsSync(join(output, 'local.json')));
  const files = readdirSync(join(output, 'app'));
  assert.ok(files.includes('browser-preload.cjs') && files.includes('connected-browser.cjs') && files.includes('browser.mjs') && files.includes('main.mjs') && files.includes('NOTICE') && files.includes('LICENSE'));
  for (const file of ['service-logs.mjs', 'service-logs.cjs', 'service-logs.html']) assert.ok(files.includes(file), file);
  assert.ok(!files.some(file => file.endsWith('.test.mjs') || file === 'local.json'));
  for (const file of ['index.html', 'animation.js', 'launch.css', 'preload.cjs', 'icon.png', 'inter/InterVariable-latin.woff2', 'inter/OFL.txt']) {
    assert.ok(existsSync(join(output, 'app/launch', file)), file);
  }
  assert.equal(JSON.parse(readFileSync(join(output, 'app/package.json'))).version, '1.2.3');
  assert.equal(readFileSync(join(output, 'web/index.html'), 'utf8'), 'fixture');
});

test('a missing installer payload and a linked resource both stop packaging', t => {
  const { input, output } = fixture(t);
  const client = join(input, 'runner-downloads/lgtm-runner-darwin-arm64');
  writeFileSync(client, '');
  assert.throws(() => stage(input, output, '1.2.3'), /nonempty/);
  if (process.platform !== 'win32') {
    writeFileSync(client, 'fixture');
    symlinkSync(client, join(input, 'editor/link'));
    assert.throws(() => stage(input, output, '1.2.3'), /Unsupported desktop resource/);
  }
});

function workerFixture(t) {
  const { input, output } = fixture(t);
  const dir = join(input, 'worker');
  mkdirSync(dir);
  const archive = join(dir, 'rootfs.tar');
  const digest = createHash('sha256').update('guest').digest('hex');
  writeFileSync(archive, 'guest');
  writeFileSync(archive + '.sha256', digest + '  rootfs.tar\n');
  return { input, output, archive, digest, work: dirname(input) };
}

test('the Windows upgrade probe rejects a stale backup or a missing or damaged guest', async t => {
  for (const fault of ['none', 'stale', 'omit', 'damage']) {
    const { work, input, digest } = workerFixture(t);
    const electron = join(work, 'electron');
    const artifact = join(work, 'setup.exe');
    mkdirSync(join(electron, 'resources'), { recursive: true });
    writeFileSync(join(electron, 'electron.exe'), 'fixture');
    const build = () => buildWindows({
      work, input, artifact, electron, version: '1.2.3', workerDigest: digest, nsis: 'fixture-compiler',
      stage, verify() {},
      run(command, args) {
        if (command === 'fixture-compiler') {
          assert.ok(args.includes('/DAPP=' + join(work, 'app')));
          assert.ok(args.includes('/DOUTPUT=' + artifact));
          assert.ok(existsSync(join(work, 'app/resources/worker/rootfs.tar')));
          writeFileSync(artifact, 'installer');
          return;
        }
        assert.equal(command, artifact);
        assert.deepEqual(args, ['/S', '/PROBE']);
        const install = join(work, 'installation');
        const app = join(install, 'lgtm-studio-app');
        const old = join(install, 'lgtm-studio-old');
        assert.ok(existsSync(join(app, 'LGTM Studio.exe')));
        assert.ok(existsSync(join(old, 'leftover')));
        assert.ok(!existsSync(join(old, 'LGTM Studio.exe')));
        if (fault !== 'stale') rmSync(old, { recursive: true });
        rmSync(app, { recursive: true });
        cpSync(join(work, 'app'), app, { recursive: true });
        writeFileSync(join(install, 'Uninstall.exe'), 'fixture');
        const archive = join(app, 'resources/worker/rootfs.tar');
        if (fault === 'omit') rmSync(archive);
        if (fault === 'damage') writeFileSync(archive, 'damaged');
      },
    });
    if (fault === 'none') await build();
    else if (fault === 'stale') await assert.rejects(build(), /stale installation files/);
    else await assert.rejects(build(), /verified Linux export/);
  }
});

test('only Windows adds the worker and the installed copy must still match the build', async t => {
  const { input, output, digest } = workerFixture(t);
  stage(input, output, '1.2.3');
  assert.ok(!existsSync(join(output, 'worker')));
  await stageWorker(input, output, digest);
  await verifyWorker(output, digest);
  assert.deepEqual(readdirSync(join(output, 'worker')).sort(), ['rootfs.tar', 'rootfs.tar.sha256']);
  writeFileSync(join(output, 'worker/rootfs.tar'), 'changed');
  await assert.rejects(verifyWorker(output, digest), /verified Linux export/);
});

test('an invalid, incomplete or replaced worker cannot reach the installer', async t => {
  for (const mutate of [
    file => rmSync(file),
    file => rmSync(file + '.sha256'),
    file => writeFileSync(file, ''),
    file => writeFileSync(file + '.sha256', '0'.repeat(64) + '  rootfs.tar\n'),
    file => writeFileSync(file + '.extra', 'unexpected'),
    file => {
      writeFileSync(file, 'replacement');
      const other = createHash('sha256').update('replacement').digest('hex');
      writeFileSync(file + '.sha256', other + '  rootfs.tar\n');
    },
  ]) {
    const { input, output, archive, digest } = workerFixture(t);
    mutate(archive);
    await assert.rejects(stageWorker(input, output, digest));
    assert.deepEqual(readdirSync(output), []);
  }
  const { input, output, archive, digest } = workerFixture(t);
  await assert.rejects(stageWorker(input, output, undefined));
  if (process.platform !== 'win32') {
    const original = join(input, 'original');
    copyFileSync(archive, original);
    rmSync(archive);
    symlinkSync(original, archive);
    await assert.rejects(stageWorker(input, output, digest));
  }
});

test('Debian packaging checks the unpacked runtime and withholds a mismatched build', {
  skip: process.platform !== 'linux' || process.arch !== 'x64' || !existsSync('/usr/bin/dpkg-deb'),
}, t => {
  const { input, output, work, args } = fixture(t);
  const root = resolve(import.meta.dirname, '../..');
  const script = 'scripts/release/desktop.mjs';
  for (const name of [script, 'scripts/release/release.mjs', 'LICENSE', 'NOTICE', 'src/client/electron/main.mjs', 'src/client/electron/package.json',
    'src/client/packaging/mac.mjs', 'src/client/packaging/control', 'src/client/packaging/lgtm-studio.desktop']) {
    mkdirSync(dirname(join(work, name)), { recursive: true });
    copyFileSync(join(root, name), join(work, name));
  }
  cpSync(join(root, 'src/client/electron/launch'), join(work, 'src/client/electron/launch'), { recursive: true });
  const dist = join(work, 'src/client/electron/node_modules/electron/dist');
  mkdirSync(join(dist, 'resources'), { recursive: true });
  const electron = JSON.parse(readFileSync(join(work, 'src/client/electron/package.json'))).devDependencies.electron;
  writeFileSync(join(dist, 'chrome-sandbox'), 'fixture');
  writeFileSync(join(dist, 'electron'), `#!/bin/sh\ntest "$ELECTRON_RUN_AS_NODE" = 1 && echo x64/${electron}\n`);
  chmodSync(join(dist, 'electron'), 0o755);
  const npm = join(work, 'npm');
  writeFileSync(npm, `#!/bin/sh
set -eu
test "$1" = install && test "$2" = --prefix && test "$8" = @playwright/test@1.64.1
mkdir -p "$3/node_modules/playwright"
echo 'if (process.argv.slice(2).join(" ") !== "install chromium" || !process.env.PLAYWRIGHT_BROWSERS_PATH) process.exit(1)' > "$3/node_modules/playwright/cli.js"
`, {mode:0o755});
  const build = () => execFileSync('/bin/sh', ['-c', 'umask 077; exec "$@"', 'build', process.execPath, join(work, script), ...args], { stdio: 'pipe', env: { ...process.env, PATH: work + ':' + process.env.PATH } });
  build();
  const artifact = join(output, 'LGTM-Studio-linux-amd64.deb');
  assert.equal(execFileSync('dpkg-deb', ['-f', artifact, 'Version'], { encoding: 'utf8' }).trim(), '1.2.3');
  const unpacked = join(work, 'unpacked');
  execFileSync('dpkg-deb', ['-x', artifact, unpacked]);
  assert.equal(lstatSync(join(unpacked, 'opt/lgtm-studio/chrome-sandbox')).mode & 0o7777, 0o4755);
  assert.ok(existsSync(join(unpacked, 'opt/lgtm-studio/resources/bin/lgtm-ui/node_modules/playwright/cli.js')));
  assert.ok(existsSync(join(unpacked, 'opt/lgtm-studio/resources/bin/lgtm-ui/Node-LICENSE')));
  rmSync(artifact);
  writeFileSync(join(input, 'bin/lgtm-runner'), '#!/bin/sh\necho 9.9.9\n');
  assert.throws(build, /Wrong installed runner version/);
  assert.deepEqual(readdirSync(output), []);
});

// Exercise the macOS orchestration on Linux using fake tool responses only.
test('macOS publication requires Apple acceptance and signs the native downloads only', {
  skip: process.platform === 'win32',
}, async t => {
  const { buildMac } = await import('../../src/client/packaging/mac.mjs');
  for (const status of ['Invalid', 'Accepted', 'Candidate']) {
    const publish = status !== 'Candidate';
    const { work } = fixture(t);
    const calls = [];
    for (const file of ['LICENSE', 'LICENSES.chromium.html']) writeFileSync(join(work, file), 'fixture');
    const build = () => buildMac({
      work, artifact: join(work, 'test.dmg'), version: '1.2.3', publish, electron: work,
      credentials: { APPLE_TEAM_ID: 'TEAM', MAC_CERTIFICATE_BASE64: 'dGVzdA==' },
      stage(_,resources) { mkdirSync(join(resources, 'bin/lgtm-ui/browsers'), {recursive:true}); },
      verify() { calls.push(['verified']); },
      run(command, args) {
        calls.push([command, ...args]);
        if (command === 'ditto' && args.length === 2) {
          for (const folder of ['Frameworks', 'Resources']) mkdirSync(join(args[1], 'Contents', folder), { recursive: true });
        }
        if (command === 'security' && args[0] === 'create-keychain') writeFileSync(args.at(-1), 'fixture');
        if (command === 'security' && args[0] === 'find-identity') {
          return { stdout: 'A'.repeat(40) + ' "Developer ID Application: Test (TEAM)"' };
        }
        if (args[0] === 'notarytool') return { stdout: JSON.stringify({ status, id: 'fixture' }) };
      },
    });
    if (!publish) {
      build();
      assert.ok(!calls.some(call => call[0] === 'security' || call[1] === 'notarytool'));
      assert.equal(calls.at(-2)[0], 'verified');
    } else if (status === 'Accepted') {
      build();
      assert.equal(calls.filter(call => call[1] === 'notarytool').length, 2);
      assert.equal(calls.filter(call => call[0] === 'spctl').length, 2);
      assert.equal(calls.at(-2)[0], 'verified');
      assert.equal(calls.at(-1)[1], 'detach');
    } else {
      assert.throws(build, /Apple did not accept/);
      assert.equal(calls.at(-1)[1], 'delete-keychain');
      assert.ok(!calls.some(call => call[0] === 'hdiutil'));
    }
    const signatures = calls.filter(call => call[0] === 'codesign' && call[1] === '--force');
    for (const call of signatures) {
      assert.equal(call[3] === '-', !publish);
      assert.equal(call.includes('runtime'), publish && !call.at(-1).endsWith('.dmg'));
    }
    const signed = signatures.map(call => call.at(-1));
    assert.ok(signed.some(file => file.endsWith('lgtm-ui/node')));
    assert.equal(signed.filter(file => file.includes('runner-downloads')).length, 2);
    assert.ok(signed.some(file => file.endsWith('lgtm-runner-darwin-arm64')));
    assert.ok(signed.some(file => file.endsWith('lgtm-act-darwin-arm64')));
  }
});
