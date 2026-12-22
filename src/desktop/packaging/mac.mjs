import { randomBytes } from 'node:crypto';
import { copyFileSync, existsSync, lstatSync, mkdirSync, readdirSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const product = 'LGTM Studio';
const appName = product + '.app';
const entitlements = join(import.meta.dirname, 'entitlements.plist');

function developerIdentity(run, work, keychain, credentials) {
  const passphrase = randomBytes(32).toString('hex');
  const p12 = join(work, 'developer.p12');
  run('security', ['create-keychain', '-p', passphrase, keychain]);
  run('security', ['set-keychain-settings', '-lut', '7200', keychain]);
  run('security', ['unlock-keychain', '-p', passphrase, keychain]);
  writeFileSync(p12, Buffer.from(credentials.MAC_CERTIFICATE_BASE64, 'base64'), { mode: 0o600 });
  run('security', ['import', p12, '-P', credentials.MAC_CERTIFICATE_PASSWORD, '-k', keychain, '-T', '/usr/bin/codesign']);
  rmSync(p12);
  run('security', ['set-key-partition-list', '-S', 'apple-tool:,apple:,codesign:', '-s', '-k', passphrase, keychain]);
  const identities = run('security', ['find-identity', '-v', '-p', 'codesigning', keychain]);
  const match = identities.stdout.match(/([A-F0-9]{40}) "Developer ID Application: .* \(([A-Z0-9]+)\)"/i);
  if (!match || match[2] !== credentials.APPLE_TEAM_ID) throw Error('A Developer ID Application certificate for this team is required');
  return match[1];
}

function notarize(run, credentials, archive, item) {
  const result = run('xcrun', ['notarytool', 'submit', archive, '--apple-id', credentials.APPLE_ID,
    '--team-id', credentials.APPLE_TEAM_ID, '--password', credentials.APPLE_APP_SPECIFIC_PASSWORD,
    '--wait', '--output-format', 'json'], { timeout: 3_600_000 });
  const submission = JSON.parse(result.stdout);
  if (submission.status !== 'Accepted') throw Error(`Apple did not accept submission ${submission.id}`);
  run('xcrun', ['stapler', 'staple', item]);
  run('xcrun', ['stapler', 'validate', item]);
}

// Work inside out so each outer signature seals the final bytes of its children.
// Never follow framework symlinks or sign data such as the Linux downloads.
function signFrameworks(dir, sign, run) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) {
      signFrameworks(path, sign, run);
      if (/\.(framework|app|xpc)$/.test(entry.name)) sign(path, entry.name.endsWith('.app'));
    } else if (entry.isFile() && (entry.name.endsWith('.dylib') || (lstatSync(path).mode & 0o111))) {
      if (run('file', ['-b', path]).stdout.includes('Mach-O')) sign(path);
    }
  }
}

export function buildMac({ work, artifact, input, version, publish, credentials, electron, stage, verify, run }) {
  const image = join(work, 'image');
  const app = join(image, appName);
  const contents = join(app, 'Contents');
  const resources = join(contents, 'Resources');
  const frameworks = join(contents, 'Frameworks');
  mkdirSync(image);
  run('ditto', [join(electron, 'Electron.app'), app]);
  symlinkSync('/Applications', join(image, 'Applications'));
  for (const file of ['LICENSE', 'LICENSES.chromium.html']) copyFileSync(join(electron, file), join(resources, file));
  stage(input, resources, version);
  const update = (plist, fields) => {
    for (const [key, value] of Object.entries(fields)) run('plutil', ['-replace', key, '-string', value, plist]);
  };
  update(join(contents, 'Info.plist'), {
    CFBundleIdentifier: 'dev.lgtmstudio.desktop', CFBundleName: product, CFBundleDisplayName: product,
    CFBundleShortVersionString: version, CFBundleVersion: version,
    NSMicrophoneUsageDescription: 'Studio uses the microphone when you start a voice call with a lead.',
  });
  for (const helper of readdirSync(frameworks).filter(name => name.endsWith('.app'))) {
    const name = helper.slice(0, -4).replace(/^Electron/, product);
    update(join(frameworks, helper, 'Contents/Info.plist'), {
      CFBundleName: name, CFBundleDisplayName: name,
      CFBundleIdentifier: 'dev.lgtmstudio.desktop.' + helper.slice(0, -4).replace(/[^a-zA-Z]/g, '').toLowerCase(),
    });
  }

  // Apple silicon requires an ad hoc signature even for local, unpublished candidates.
  const keychain = join(work, 'release.keychain-db');
  try {
    const identity = publish ? developerIdentity(run, work, keychain, credentials) : '-';
    // Ad hoc signatures have no Team ID. Hardened library validation then
    // rejects Electron's own framework. Published apps use Developer ID.
    const sign = (path, jit = false) => {
      run('codesign', ['--force', '--sign', identity, ...(publish ? ['--keychain', keychain, '--timestamp'] : []),
        ...(publish && path !== artifact ? ['--options', 'runtime'] : []), ...(jit ? ['--entitlements', entitlements] : []), path]);
    };
    signFrameworks(frameworks, sign, run);
    sign(join(resources, 'bin/lgtm-ui/node'), true);
    signFrameworks(join(resources, 'bin/lgtm-ui/browsers'), sign, run);
    for (const file of ['bin/lgtm-client', 'bin/lgtm-server', 'bin/lgtm-log-forwarder', 'bin/lgtm-act',
      'client-downloads/lgtm-client-darwin-arm64', 'client-downloads/lgtm-act-darwin-arm64']) {
      sign(join(resources, file));
    }
    sign(app, true);
    if (publish) {
      const zip = join(work, 'app.zip');
      run('ditto', ['-c', '-k', '--keepParent', app, zip]);
      notarize(run, credentials, zip, app);
    }
    run('hdiutil', ['create', '-volname', product, '-srcfolder', image, '-format', 'UDZO', artifact]);
    if (publish) {
      sign(artifact);
      notarize(run, credentials, artifact, artifact);
      run('codesign', ['--verify', '--strict', artifact]);
      run('spctl', ['--assess', '--type', 'open', '--context', 'context:primary-signature', artifact]);
    }
  } finally {
    if (publish && existsSync(keychain)) run('security', ['delete-keychain', keychain]);
  }

  run('hdiutil', ['verify', artifact]);
  const mount = join(work, 'mounted');
  run('hdiutil', ['attach', '-nobrowse', '-readonly', '-mountpoint', mount, artifact]);
  try {
    const installed = join(mount, appName);
    run('codesign', ['--verify', '--deep', '--strict', installed]);
    if (publish) {
      run('xcrun', ['stapler', 'validate', installed]);
      run('spctl', ['--assess', '--type', 'execute', installed]);
    }
    verify(join(installed, 'Contents/MacOS/Electron'), join(installed, 'Contents/Resources'), version);
  } finally {
    run('hdiutil', ['detach', mount]);
  }
}
