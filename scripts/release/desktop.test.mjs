import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import {
  chmodSync, copyFileSync, existsSync, lstatSync, mkdirSync, mkdtempSync,
  readFileSync, readdirSync, rmSync, symlinkSync, writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import test from 'node:test';
import { options, stage } from './desktop.mjs';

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
    'editor-provenance/OpenPencil-LICENSE', 'client-downloads/install-client.sh',
    'client-downloads/lgtm-client.service', 'client-downloads/dev.lgtmstudio.client.plist']) write(file);
  for (const target of ['linux-amd64', 'linux-arm64', 'darwin-arm64']) {
    for (const name of ['client', 'act']) write(`client-downloads/lgtm-${name}-${target}`);
  }
  const suffix = process.platform === 'win32' ? '.exe' : '';
  write('bin/lgtm-client' + suffix, '#!/bin/sh\ntest "$1" = version && echo 1.2.3\n');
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
  assert.ok(files.includes('main.mjs') && files.includes('NOTICE') && files.includes('LICENSE'));
  assert.ok(!files.some(file => file.endsWith('.test.mjs') || file === 'local.json'));
  assert.equal(JSON.parse(readFileSync(join(output, 'app/package.json'))).version, '1.2.3');
  assert.equal(readFileSync(join(output, 'web/index.html'), 'utf8'), 'fixture');
});

test('a missing installer payload and a linked resource both stop packaging', t => {
  const { input, output } = fixture(t);
  const client = join(input, 'client-downloads/lgtm-client-darwin-arm64');
  writeFileSync(client, '');
  assert.throws(() => stage(input, output, '1.2.3'), /nonempty/);
  if (process.platform !== 'win32') {
    writeFileSync(client, 'fixture');
    symlinkSync(client, join(input, 'editor/link'));
    assert.throws(() => stage(input, output, '1.2.3'), /Unsupported desktop resource/);
  }
});

test('Debian packaging checks the unpacked runtime and withholds a mismatched build', {
  skip: process.platform !== 'linux' || process.arch !== 'x64' || !existsSync('/usr/bin/dpkg-deb'),
}, t => {
  const { input, output, work, args } = fixture(t);
  const root = resolve(import.meta.dirname, '../..');
  const script = 'scripts/release/desktop.mjs';
  for (const name of [script, 'LICENSE', 'NOTICE', 'src/desktop/main.mjs', 'src/desktop/package.json',
    'src/desktop/packaging/mac.mjs', 'src/desktop/packaging/control', 'src/desktop/packaging/lgtm-studio.desktop']) {
    mkdirSync(dirname(join(work, name)), { recursive: true });
    copyFileSync(join(root, name), join(work, name));
  }
  const dist = join(work, 'src/desktop/node_modules/electron/dist');
  mkdirSync(join(dist, 'resources'), { recursive: true });
  const electron = JSON.parse(readFileSync(join(work, 'src/desktop/package.json'))).devDependencies.electron;
  writeFileSync(join(dist, 'chrome-sandbox'), 'fixture');
  writeFileSync(join(dist, 'electron'), `#!/bin/sh\ntest "$ELECTRON_RUN_AS_NODE" = 1 && echo x64/${electron}\n`);
  chmodSync(join(dist, 'electron'), 0o755);
  const build = () => execFileSync(process.execPath, [join(work, script), ...args], { stdio: 'pipe' });
  build();
  const artifact = join(output, 'LGTM-Studio-linux-amd64.deb');
  assert.equal(execFileSync('dpkg-deb', ['-f', artifact, 'Version'], { encoding: 'utf8' }).trim(), '1.2.3');
  const unpacked = join(work, 'unpacked');
  execFileSync('dpkg-deb', ['-x', artifact, unpacked]);
  assert.equal(lstatSync(join(unpacked, 'opt/lgtm-studio/chrome-sandbox')).mode & 0o7777, 0o4755);
  rmSync(artifact);
  writeFileSync(join(input, 'bin/lgtm-client'), '#!/bin/sh\necho 9.9.9\n');
  assert.throws(build, /Wrong installed client version/);
  assert.deepEqual(readdirSync(output), []);
});

// Exercise the macOS orchestration on Linux using fake tool responses only.
test('macOS publication requires Apple acceptance and signs the native downloads only', {
  skip: process.platform === 'win32',
}, async t => {
  const { buildMac } = await import('../../src/desktop/packaging/mac.mjs');
  for (const status of ['Invalid', 'Accepted']) {
    const { work } = fixture(t);
    const calls = [];
    for (const file of ['LICENSE', 'LICENSES.chromium.html']) writeFileSync(join(work, file), 'fixture');
    const build = () => buildMac({
      work, artifact: join(work, 'test.dmg'), version: '1.2.3', publish: true, electron: work,
      credentials: { APPLE_TEAM_ID: 'TEAM', MAC_CERTIFICATE_BASE64: 'dGVzdA==' },
      stage() {},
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
    if (status === 'Accepted') {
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
    const signed = calls.filter(call => call[0] === 'codesign' && call[1] === '--force').map(call => call.at(-1));
    assert.equal(signed.filter(file => file.includes('client-downloads')).length, 2);
    assert.ok(signed.some(file => file.endsWith('lgtm-client-darwin-arm64')));
    assert.ok(signed.some(file => file.endsWith('lgtm-act-darwin-arm64')));
  }
});
